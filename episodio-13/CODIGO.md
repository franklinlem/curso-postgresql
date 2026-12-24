# Código — Episódio 13: Busca textual, full-text search e pg_trgm

Testado no frank-note (PostgreSQL 19.0, banco `loja` no estado final do
episódio 12: `produtos.atributos` jsonb com constraint de marca,
`pedidos_historico` com 1 milhão de linhas, `clientes_historico` com
50 mil, loja original intacta). Módulo 4, Recursos que só o Postgres
tem. Buscar produto com `LIKE '%teclados%'` não acha "Teclado", e
`'%ergonomica%'` não acha "ergonômica": LIKE compara caractere a
caractere, sem entender português. Full-text search reduz palavras ao
radical, ignora stopwords e ordena por relevância; pg_trgm compara
pedaços de três letras e perdoa erro de digitação. Estado final:
`produtos.descricao` preenchida, coluna gerada `produtos.busca`
(tsvector em português), índices GIN `idx_produtos_busca_gin` e
`idx_produtos_nome_trgm`, extensões `pg_trgm` 1.6 e `unaccent` 1.1
instaladas, monitor com `voltagem` nos atributos, tabelas de
demonstração removidas e loja intacta — base do episódio 14
(pgvector). Tempos e tamanhos variam por máquina; os abaixo são os
reais desta gravação de teste.

## Cena 1 — Revisão do exercício do episódio 12
`voltagem` só faz sentido em quem liga na tomada: dos 7 produtos, só o
monitor — teclado e webcam são USB, mouse e headset têm bateria,
cadeira não liga em nada. Ficou `voltagem: "bivolt"` no monitor,
listado com `?`. E a consulta combinada com `@>` por marca e
`sem_fio` devolve os dois teclados KeyPro com fio.

```sql
UPDATE produtos SET atributos = atributos || '{"voltagem":"bivolt"}'
WHERE id = 3;
-- UPDATE 1

SELECT id, nome, atributos->>'voltagem' FROM produtos
WHERE atributos ? 'voltagem';
-- 3 | Monitor 27 pol | bivolt

SELECT id, nome FROM produtos
WHERE atributos @> '{"marca":"KeyPro","sem_fio":false}';
-- 7 | Teclado ABNT2
-- 1 | Teclado mecânico
```

## Cena 2 — Por que LIKE não basta: tsvector e tsquery em português
Plural e acento quebram o LIKE: as duas buscas voltam vazias. O
`to_tsvector('portuguese', ...)` faz o trabalho linguístico: reduz
"Teclados mecânicos" aos radicais `tecl` e `mecân`, descarta a
stopword "para" e "e", e guarda a posição de cada termo. Com a
configuração `english`, nada disso acontece — "para" e "e" viram
termos e os radicais ficam errados para o português. A consulta vira
`tsquery` com operadores `&`, `|` e `!`, e o casamento é o operador
`@@`: buscar "teclado" acha "Teclados". Para texto digitado pelo
usuário, `plainto_tsquery` junta tudo com `&` e
`websearch_to_tsquery` entende sintaxe de buscador (aspas, OR, sinal
de menos).

```sql
SELECT id, nome FROM produtos WHERE nome ILIKE '%teclados%';
-- (0 rows)  <- plural não casa

SELECT id, nome FROM produtos WHERE nome ILIKE '%ergonomica%';
-- (0 rows)  <- sem acento não casa

SELECT to_tsvector('portuguese',
  'Teclados mecânicos para jogos e escritório');
-- 'escritóri':6 'jog':4 'mecân':2 'tecl':1

SELECT to_tsvector('english',
  'Teclados mecânicos para jogos e escritório');
-- 'e':5 'escritório':6 'jogo':4 'mecânico':2 'para':3 'teclado':1

SELECT to_tsquery('portuguese', 'teclado & mecanico');
-- 'tecl' & 'mecan'

SELECT to_tsvector('portuguese','Teclados mecânicos')
       @@ to_tsquery('portuguese','teclado');
-- t

SELECT plainto_tsquery('portuguese','teclado mecânico sem fio');
-- 'tecl' & 'mecân' & 'fio'

SELECT websearch_to_tsquery('portuguese','teclado -sem fio "ABNT2"');
-- 'tecl' & 'fio' & 'abnt2'   <- o -sem vira negação do fio
```

## Cena 3 — Descrição e coluna gerada de busca
Produto sem descrição é produto que ninguém acha. Nova coluna
`descricao` preenchida nos 7 produtos e uma coluna **gerada**
`busca tsvector` com nome + descrição: o Postgres recalcula sozinho a
cada INSERT/UPDATE, sem trigger e sem risco de dessincronizar. Note
que "cadeira" aparece duas vezes no vetor (nome e descrição) com
posições 1 e 3 — frequência conta no ranking. Buscar pelo radical
`jogo` acha os 4 produtos que falam de jogos, inclusive o monitor,
cuja descrição cita jogos sem a palavra estar no nome.

```sql
ALTER TABLE produtos ADD COLUMN descricao text;

UPDATE produtos SET descricao = CASE id
 WHEN 1 THEN 'Teclado mecânico com switches vermelhos, iluminação RGB e cabo removível para jogos'
 WHEN 2 THEN 'Mouse sem fio leve, sensor preciso e bateria de longa duração para escritório e jogos'
 WHEN 3 THEN 'Monitor de 27 polegadas com alta taxa de atualização para jogos e trabalho'
 WHEN 4 THEN 'Cadeira ergonômica com apoio lombar ajustável para longas jornadas de trabalho'
 WHEN 5 THEN 'Headset gamer sem fio com microfone removível e som surround para jogos online'
 WHEN 6 THEN 'Webcam de alta definição para reuniões, aulas e transmissões ao vivo'
 WHEN 7 THEN 'Teclado ABNT2 silencioso para digitação confortável no escritório'
END;
-- UPDATE 7

ALTER TABLE produtos ADD COLUMN busca tsvector
  GENERATED ALWAYS AS
  (to_tsvector('portuguese', nome || ' ' || coalesce(descricao,'')))
  STORED;

SELECT id, nome, busca FROM produtos WHERE id IN (1,4);
-- 4 | Cadeira ergonômica | 'ajust':8 'apoi':6 'cadeir':1,3 'ergonôm':2,4
--                          'jorn':11 'lomb':7 'long':10 'trabalh':13
-- 1 | Teclado mecânico   | 'cab':11 'ilumin':8 'jog':14 'mecân':2,4
--                          'remov':12 'rgb':9 'switch':6 'tecl':1,3
--                          'vermelh':7

SELECT id, nome FROM produtos
WHERE busca @@ to_tsquery('portuguese','jogo');
-- 5 Headset gamer | 1 Teclado mecânico | 2 Mouse sem fio | 3 Monitor

SELECT id, nome FROM produtos
WHERE busca @@ websearch_to_tsquery('portuguese','trabalho OR escritório');
-- 4 Cadeira ergonômica | 7 Teclado ABNT2 | 2 Mouse sem fio | 3 Monitor
```

## Cena 4 — Ranking: ts_rank, pesos e destaque
Busca boa ordena. `ts_rank` pontua pela frequência e proximidade dos
termos: "teclado | jogo" põe o teclado mecânico no topo (0,0684,
tem os dois termos, repetidos), o ABNT2 em seguida (0,0380, só
teclado) e os demais empatados (0,0304, só jogos). Com `setweight`,
termo no nome vale peso A e na descrição peso B — é assim que título
pesa mais que corpo. E `ts_headline` devolve o trecho com o termo
destacado, pronto para a tela de resultados.

```sql
SELECT id, nome,
  round(ts_rank(busca, to_tsquery('portuguese','teclado | jogo'))::numeric,4) AS rank
FROM produtos
WHERE busca @@ to_tsquery('portuguese','teclado | jogo')
ORDER BY rank DESC;
-- 1 Teclado mecânico 0.0684
-- 7 Teclado ABNT2    0.0380
-- 5 Headset gamer    0.0304
-- 2 Mouse sem fio    0.0304
-- 3 Monitor 27 pol   0.0304

SELECT setweight(to_tsvector('portuguese','Teclado mecânico'),'A')
    || setweight(to_tsvector('portuguese','para jogos'),'B');
-- 'jog':4B 'mecân':2A 'tecl':1A

SELECT ts_headline('portuguese', descricao,
  plainto_tsquery('portuguese','jogos'),
  'StartSel=<b>, StopSel=</b>')
FROM produtos WHERE id = 1;
-- Teclado mecânico com switches vermelhos, iluminação RGB e cabo
-- removível para <b>jogos</b>
```

## Cena 5 — Índice GIN em escala: 200 mil documentos
Sem índice, cada busca relê todos os vetores: Parallel Seq Scan,
68 ms para achar 40 mil documentos em 200 mil. Com GIN sobre a coluna
`busca`, Bitmap Index Scan em 23 ms — e o ganho cresce com o tamanho
da tabela e com a seletividade da consulta. O índice tem 12 MB: é o
preço de responder busca textual sem varrer a tabela. Na loja real, o
mesmo GIN vai em `produtos.busca` (cena 9).

```sql
CREATE TABLE busca_demo AS
SELECT g AS id,
  (ARRAY['teclado mecanico rgb','mouse sem fio','monitor gamer 165hz',
         'cadeira ergonomica','headset com microfone'])[1+g%5]
  || ' modelo ' || g || ' produto para escritorio e jogos numero ' || g
  AS texto
FROM generate_series(1, 200000) g;

ALTER TABLE busca_demo ADD COLUMN busca tsvector
  GENERATED ALWAYS AS (to_tsvector('portuguese', texto)) STORED;
ANALYZE busca_demo;

EXPLAIN ANALYZE SELECT count(*) FROM busca_demo
WHERE busca @@ to_tsquery('portuguese','teclado & rgb');
-- Parallel Seq Scan ... rows=13333.33 loops=3
-- Execution Time: 68.127 ms

CREATE INDEX idx_busca_demo_gin ON busca_demo USING gin(busca);
ANALYZE busca_demo;

EXPLAIN ANALYZE SELECT count(*) FROM busca_demo
WHERE busca @@ to_tsquery('portuguese','teclado & rgb');
-- Bitmap Index Scan on idx_busca_demo_gin ... rows=40000
-- Execution Time: 22.788 ms

SELECT pg_size_pretty(pg_relation_size('idx_busca_demo_gin'));
-- 12 MB
```

## Cena 6 — pg_trgm: busca que perdoa erro de digitação
Full-text não acha "mecaniko" — o radical é outro. O `pg_trgm` quebra
o texto em trigramas (pedaços de três letras) e mede semelhança de 0
a 1: "teclado mecanico" contra "teclado mecaniko" dá 0,7; "mouse"
contra "mause", 0,333; coisas sem relação, 0. O operador `%` filtra
pela semelhança mínima (limiar padrão 0,3): buscar "teclado mecaniko"
nos produtos devolve os dois teclados, o mecânico com 0,478.

```sql
CREATE EXTENSION IF NOT EXISTS pg_trgm;

SELECT similarity('teclado mecanico','teclado mecaniko'),
       similarity('mouse','mause'),
       similarity('monitor','cadeira');
-- 0.7 | 0.33333334 | 0

SELECT id, nome, round(similarity(nome,'teclado mecaniko')::numeric,3) AS sim
FROM produtos ORDER BY sim DESC LIMIT 3;
-- 1 Teclado mecânico 0.478
-- 7 Teclado ABNT2    0.348
-- 2 Mouse sem fio    0.033

SELECT id, nome FROM produtos WHERE nome % 'teclado mecaniko';
-- 7 Teclado ABNT2 | 1 Teclado mecânico

SHOW pg_trgm.similarity_threshold;
-- 0.3
```

## Cena 7 — Trigram em escala e a armadilha do texto longo
Índice GIN com `gin_trgm_ops` acelera `%`, `LIKE` e `ILIKE` com `%`
no meio — coisa que B-tree nenhum faz. Nos 200 mil documentos, o
`ILIKE '%mecanico%'` usa Bitmap Index Scan e cai para 106 ms. Mas
atenção à armadilha: `texto % 'teclado mecaniko rgb'` no texto longo
inteiro devolve **zero** linhas, mesmo com índice — a semelhança do
documento inteiro fica abaixo do limiar 0,3, e o recheck descarta os
40 mil candidatos. Semelhança de texto longo se mede com
`word_similarity` e o operador `<%`, que compara com o melhor trecho:
"teclado mecaniko" contra os nomes dá 0,647 no teclado mecânico e o
`<%` devolve só ele.

```sql
EXPLAIN ANALYZE SELECT count(*) FROM busca_demo
WHERE texto % 'teclado mecaniko rgb';
-- Parallel Seq Scan ... Execution Time: 1502.825 ms, count = 0

CREATE INDEX idx_busca_demo_trgm ON busca_demo
  USING gin(texto gin_trgm_ops);
ANALYZE busca_demo;

EXPLAIN ANALYZE SELECT count(*) FROM busca_demo
WHERE texto % 'teclado mecaniko rgb';
-- Bitmap Index Scan ... Rows Removed by Index Recheck: 40000
-- Execution Time: 534.686 ms, count = 0  <- limiar não atingido

SELECT pg_size_pretty(pg_relation_size('idx_busca_demo_trgm'));
-- 18 MB

EXPLAIN ANALYZE SELECT count(*) FROM busca_demo
WHERE texto ILIKE '%mecanico%';
-- Bitmap Index Scan on idx_busca_demo_trgm ... rows=40000
-- Execution Time: 106.000 ms

SELECT round(word_similarity('teclado mecaniko', nome)::numeric,3), nome
FROM produtos ORDER BY 1 DESC LIMIT 3;
-- 0.647 Teclado mecânico | 0.471 Teclado ABNT2 | 0.059 Mouse sem fio

SELECT nome FROM produtos WHERE 'teclado mecaniko' <% nome;
-- Teclado mecânico
```

## Cena 8 — Acento: unaccent
Quem digita "ergonomica" sem acento quer achar "ergonômica". A
extensão `unaccent` remove os acentos dos dois lados da comparação:
similaridade 1 entre a versão limpa e a busca, e o LIKE passa a
encontrar a cadeira. Aviso honesto: `unaccent` não é IMMUTABLE, então
não entra direto em índice de expressão — em produção, o caminho é
guardar a versão sem acento numa coluna gerada ou usar a configuração
de full-text com dicionário unaccent.

```sql
CREATE EXTENSION IF NOT EXISTS unaccent;

SELECT unaccent('Cadeira ergonômica'),
       similarity(unaccent(lower('Cadeira ergonômica')),
                  'cadeira ergonomica');
-- Cadeira ergonomica | 1

SELECT id, nome FROM produtos
WHERE unaccent(lower(nome)) LIKE '%ergonomica%';
-- 4 | Cadeira ergonômica
```

## Cena 9 — Busca completa na loja: FTS + trigram juntos
Índices definitivos nos produtos: GIN na coluna `busca` e GIN trigram
no `nome`. A consulta final combina as duas estratégias: full-text
para quem digitou certo ("teclado jogos", rank 0,0450) e trigram como
rede de segurança para quem digitou errado ("teclado mecaniko",
sim 0,478) — o teclado mecânico aparece pelos dois caminhos, o ABNT2
só pelo trigram. É esse o desenho de busca de e-commerce de verdade,
sem sair do Postgres.

```sql
CREATE INDEX idx_produtos_busca_gin ON produtos USING gin(busca);
CREATE INDEX idx_produtos_nome_trgm ON produtos
  USING gin(nome gin_trgm_ops);

WITH q AS (SELECT plainto_tsquery('portuguese','teclado jogos') AS tsq)
SELECT p.id, p.nome,
  round(ts_rank(p.busca, q.tsq)::numeric,4) AS rank,
  round(similarity(p.nome,'teclado mecaniko')::numeric,3) AS sim
FROM produtos p, q
WHERE p.busca @@ q.tsq OR p.nome % 'teclado mecaniko'
ORDER BY rank DESC, sim DESC;
-- 1 Teclado mecânico rank 0.0450 sim 0.478
-- 7 Teclado ABNT2    rank 0.0000 sim 0.348

DROP TABLE busca_demo;

SELECT (SELECT count(*) FROM pedidos_historico)  historico,
       (SELECT count(*) FROM clientes_historico) clientes_hist,
       (SELECT count(*) FROM produtos)           produtos;
-- 1000000 | 50000 | 7

SELECT extname, extversion FROM pg_extension ORDER BY 1;
-- pg_trgm 1.6 | plpgsql 1.0 | unaccent 1.1
```

## Cena 10 — Exercício e ponte
- Exercício: crie uma busca que receba "cadeira confortavel" (sem
  acento, palavra que não está na descrição) e devolva a cadeira
  ergonômica — combine `unaccent` com trigram e explique por que o
  full-text sozinho não resolve. Depois ajuste
  `pg_trgm.similarity_threshold` para 0,5 na sessão e veja quem some
  da busca por "teclado mecaniko".
- Ponte: "Busca por palavra, com ranking e perdão para erro de
  digitação. No Episódio 14, a busca deixa de ser por palavra e vira
  por significado: vetores, embeddings e pgvector, a ponte do
  Postgres com IA."

## Prompt de foco (NotebookLM)
Mostre o SQL e as saídas completas na tela em pelo menos 70% dos
slides: a revisão com voltagem bivolt só no monitor e o @> devolvendo
os dois teclados KeyPro, o LIKE falhando no plural e no acento contra
o to_tsvector em português reduzindo para 'tecl' e 'mecân' e
descartando stopwords (e a configuração english errando tudo), a
coluna gerada busca com posições repetidas e a busca por 'jogo'
achando 4 produtos, ts_rank ordenando 0,0684 contra 0,0380 e 0,0304,
setweight com pesos A e B e o ts_headline destacando <b>jogos</b>, o
GIN em 200 mil documentos derrubando 68 ms para 23 ms com índice de
12 MB, similarity dando 0,7 para o erro de digitação e o operador %
achando os teclados com limiar 0,3, o trigram em escala com ILIKE a
106 ms mas o % no texto longo devolvendo zero pelo limiar e o
word_similarity resgatando com 0,647, unaccent achando a cadeira sem
acento, e a busca final combinando FTS e trigram com rank e sim lado
a lado. Formato Explicativo, estilo Clássico, revisar notas ligado.
