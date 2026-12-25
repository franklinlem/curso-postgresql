# Código — Episódio 14: Vetores e IA, pgvector

Testado no frank-note (PostgreSQL 19.0). A loja segue no estado
final do episódio 13 (`produtos.descricao` + coluna gerada `busca`,
índices GIN de busca e trigram, `pg_trgm` e `unaccent`,
`pedidos_historico` com 1 milhão de linhas, `clientes_historico` com
50 mil). Fecha o Módulo 4, Recursos que só o Postgres tem. Até aqui
a busca era por palavra: full-text entende português, trigram perdoa
erro de digitação — mas nenhum dos dois sabe que "setup para jogar"
tem a ver com headset, teclado mecânico e monitor. Embedding é a
tradução de um texto para uma lista de números (um vetor) em que
significados parecidos ficam perto um do outro; pgvector guarda
esses vetores no Postgres e busca os vizinhos mais próximos, com
índice HNSW ou IVFFlat. É a peça que liga o banco a IA: busca
semântica e RAG sem sair do Postgres. Estado final: loja intacta
(1.000.000 / 50.000 / 7 conferidos) — as cenas de vetor rodam num
container demo descartável com a imagem `pgvector/pgvector:pg19`,
porque a imagem oficial `postgres:19` não traz a extensão; em
produção, troca-se a imagem da stack e o volume continua o mesmo.
Base do episódio 15 (Módulo 5, Produção: roles e RLS). Tempos e
tamanhos variam por máquina; os abaixo são os reais desta gravação
de teste.

## Cena 1 — Revisão do exercício do episódio 13
"cadeira confortavel": o full-text devolve zero — `confortavel` não
está em nenhuma descrição e o `&` exige os dois radicais. O trigram
com `unaccent` acha a cadeira, mas em segundo: o teclado ABNT2 ganha
porque a descrição dele tem literalmente "confortável". Palavra
certa no produto errado — é o limite da busca por palavra e a
motivação do episódio. E com `similarity_threshold` em 0,5, a busca
por "teclado mecaniko" (sim 0,478) some.

```sql
SELECT id, nome FROM produtos
WHERE busca @@ plainto_tsquery('portuguese','cadeira confortavel');
-- (0 rows)  <- 'confortavel' nao esta em nenhuma descricao

SELECT id, nome,
  round(word_similarity(unaccent(lower('cadeira confortavel')),
        unaccent(lower(nome||' '||descricao)))::numeric,3) sim
FROM produtos ORDER BY sim DESC LIMIT 3;
-- 7 | Teclado ABNT2      | 0.632  <- "confortável" está na descrição dele
-- 4 | Cadeira ergonômica | 0.421
-- 1 | Teclado mecânico   | 0.147

SET pg_trgm.similarity_threshold = 0.5;
SELECT id, nome FROM produtos WHERE nome % 'teclado mecaniko';
-- (0 rows)  <- sim era 0.478, abaixo do novo limiar
```

## Cena 2 — Instalação: a imagem oficial não traz pgvector
Na stack do curso (`postgres:19`), `vector` nem aparece nas
extensões disponíveis. O caminho é a imagem oficial do projeto,
`pgvector/pgvector:pg19` — mesmo PostgreSQL 19, com a extensão
compilada. No compose do aluno, é trocar uma linha:
`image: pgvector/pgvector:pg19` (o volume `pgdata` continua
valendo). Aqui as cenas rodam num container demo descartável com
essa imagem, sem mexer na stack da loja.

```sql
-- na stack do curso (postgres:19):
SELECT name FROM pg_available_extensions WHERE name = 'vector';
-- (0 rows)

-- no container demo (pgvector/pgvector:pg19):
CREATE EXTENSION vector;
SELECT extname, extversion FROM pg_extension ORDER BY 1;
-- plpgsql | 1.0
-- vector  | 1.0.0
```

```yaml
# compose.yaml do aluno: so muda a imagem
services:
  db:
    image: pgvector/pgvector:pg19
```

## Cena 3 — Embedding: significado vira vetor
Na vida real, quem gera o embedding é um modelo de IA (OpenAI,
modelos abertos etc.): texto entra, vetor de 384, 768 ou 1536
dimensões sai, e cada dimensão captura um traço de significado que
ninguém nomeia. Para enxergar, aqui os vetores são de 8 dimensões
nomeadas à mão — [jogos, escritório, conforto, áudio, vídeo,
digitação, tela, mobilidade] — com valores que um modelo
plausivelmente daria. A coluna é `vector(8)`: a dimensão é parte do
tipo, e misturar vetores de modelos diferentes na mesma coluna é
erro de modelagem, porque os espaços não são comparáveis.

```sql
CREATE TABLE produtos (
  id int PRIMARY KEY, nome text, preco numeric(10,2),
  embedding vector(8)
);
-- dimensoes: [jogos, escritorio, conforto, audio, video, digitacao, tela, mobilidade]
INSERT INTO produtos VALUES
 (1,'Teclado mecânico',  349.90, '[0.95,0.30,0.20,0.05,0.05,0.90,0.05,0.10]'),
 (2,'Mouse sem fio',     149.90, '[0.60,0.80,0.40,0.02,0.02,0.10,0.02,0.95]'),
 (3,'Monitor 27 pol',    1299.00,'[0.85,0.70,0.30,0.05,0.90,0.02,0.98,0.05]'),
 (4,'Cadeira ergonômica',899.00, '[0.20,0.85,0.98,0.01,0.01,0.05,0.01,0.05]'),
 (5,'Headset gamer',     299.90, '[0.95,0.20,0.50,0.98,0.05,0.01,0.01,0.60]'),
 (6,'Webcam HD',         249.90, '[0.10,0.90,0.10,0.40,0.95,0.01,0.30,0.40]'),
 (7,'Teclado ABNT2',     119.90, '[0.05,0.95,0.60,0.01,0.01,0.98,0.01,0.20]');
-- INSERT 0 7

SELECT vector_dims(embedding) FROM produtos WHERE id = 1;
-- 8
```

## Cena 4 — Busca semântica: distância de cosseno
A pergunta também vira vetor, no mesmo espaço. "Quero montar um
setup para jogar" não contém "headset" nem "monitor", mas o vetor
da pergunta aponta para jogos/áudio/tela — e os três produtos do
setup aparecem no topo. O operador `<=>` é a distância de cosseno
(0 = mesma direção); similaridade é `1 - distância`. E a busca que
o trigram errou na Cena 1, aqui acerta de primeira: "cadeira
confortável para trabalhar" devolve a cadeira com 0,992, porque o
vetor fala de conforto e escritório, não da palavra.

```sql
SELECT id, nome,
  round((1 - (embedding <=> '[0.95,0.10,0.30,0.60,0.40,0.50,0.60,0.20]'))::numeric,3) similaridade
FROM produtos
ORDER BY embedding <=> '[0.95,0.10,0.30,0.60,0.40,0.50,0.60,0.20]'
LIMIT 4;
-- 5 | Headset gamer    | 0.775
-- 1 | Teclado mecânico | 0.767
-- 3 | Monitor 27 pol   | 0.760
-- 6 | Webcam HD       | 0.510

SELECT id, nome,
  round((1 - (embedding <=> '[0.05,0.90,0.95,0.01,0.01,0.10,0.01,0.05]'))::numeric,3) similaridade
FROM produtos
ORDER BY embedding <=> '[0.05,0.90,0.95,0.01,0.01,0.10,0.01,0.05]'
LIMIT 3;
-- 4 | Cadeira ergonômica | 0.992
-- 7 | Teclado ABNT2      | 0.776
-- 2 | Mouse sem fio      | 0.628
```

## Cena 5 — Os operadores de distância
Três operadores principais: `<->` distância euclidiana (L2), `<=>`
distância de cosseno e `<#>` produto interno negativo (negativo
porque o Postgres ordena do menor para o maior e produto interno
maior é "mais parecido"). Cosseno mede ângulo, não tamanho: [1,1] e
[2,2] têm distância de cosseno 0 e L2 de 1,414. Para embeddings de
texto, o padrão é cosseno — ou produto interno se os vetores já
vierem normalizados do modelo. O índice precisa casar com o
operador: `vector_cosine_ops`, `vector_l2_ops` ou `vector_ip_ops`.

```sql
SELECT '[1,0,0]'::vector(3) <-> '[0,1,0]'::vector(3) AS l2,
       '[1,0,0]'::vector(3) <=> '[0,1,0]'::vector(3) AS cosseno,
       '[1,0,0]'::vector(3) <#> '[0,1,0]'::vector(3) AS prod_interno_neg;
-- 1.4142135623730951 | 1 | -0

SELECT '[1,1]'::vector(2) <=> '[2,2]'::vector(2) AS mesmo_angulo,
       '[1,1]'::vector(2) <-> '[2,2]'::vector(2) AS l2_diferente;
-- 0 | 1.4142135623730951
```

## Cena 6 — Vetor com filtro relacional
A vantagem de estar no Postgres: similaridade e regra de negócio na
mesma consulta. Setup gamer até R$ 400: o monitor (0,760) sai pelo
preço e a webcam entra no top 3. Em escala, filtro muito seletivo
com índice vetorial pede atenção — o índice devolve vizinhos e o
filtro corta depois; se sobrar pouco, aumente o `LIMIT` interno ou
o `hnsw.ef_search`.

```sql
SELECT id, nome, preco,
  round((1 - (embedding <=> '[0.95,0.10,0.30,0.60,0.40,0.50,0.60,0.20]'))::numeric,3) sim
FROM produtos WHERE preco <= 400
ORDER BY embedding <=> '[0.95,0.10,0.30,0.60,0.40,0.50,0.60,0.20]'
LIMIT 3;
-- 5 | Headset gamer    | 299.90 | 0.775
-- 1 | Teclado mecânico | 349.90 | 0.767
-- 6 | Webcam HD       | 249.90 | 0.510
```

## Cena 7 — Em escala: 100 mil vetores de 384 dimensões
384 é a dimensão de modelos abertos populares (família MiniLM).
100 mil documentos ocupam 158 MB só de vetor. Sem índice, achar os
5 vizinhos do documento 42 é Parallel Seq Scan calculando 100 mil
distâncias: 272 ms. Exato, mas não escala — 10 milhões de vetores
seriam dezenas de segundos por consulta. Detalhe da geração: sem o
`+ g*0`, a subconsulta do `random()` é avaliada uma vez só e todos
os vetores nascem idênticos (distância 0 para todo mundo).

```sql
SELECT setseed(0.42);
CREATE TABLE documentos (id int PRIMARY KEY, titulo text, embedding vector(384));
INSERT INTO documentos
SELECT g, 'documento ' || g,
  (SELECT array_agg(random()*2-1 + g*0 ORDER BY d)::vector(384)
   FROM generate_series(1,384) d)
FROM generate_series(1,100000) g;
-- INSERT 0 100000   (15 s)

SELECT pg_size_pretty(pg_total_relation_size('documentos'));
-- 158 MB

EXPLAIN (ANALYZE, COSTS OFF)
SELECT id FROM documentos
ORDER BY embedding <=> (SELECT embedding FROM documentos WHERE id=42)
LIMIT 5;
-- -> Parallel Seq Scan on documentos
-- Execution Time: 272.147 ms
```

## Cena 8 — Índice HNSW: grafo de vizinhos
HNSW monta um grafo em camadas ligando cada vetor aos vizinhos
próximos; a busca navega pelo grafo em vez de varrer a tabela.
272 ms viram 15,9 ms, e os 5 vizinhos são os mesmos da busca exata
neste teste. O preço: índice de 195 MB (maior que a tabela) e build
de 1min47 — com `maintenance_work_mem` em 512 MB; no padrão de
64 MB o grafo não cabe na memória e o build demora bem mais (o
aviso aparece no log). Busca é aproximada: `hnsw.ef_search` (padrão
40) controla quantos candidatos a busca examina — maior, mais
preciso e mais lento. Parâmetros de build: `m` (conexões por nó,
padrão 16) e `ef_construction` (padrão 64).

```sql
SET maintenance_work_mem = '512MB';
CREATE INDEX idx_doc_hnsw ON documentos
  USING hnsw (embedding vector_cosine_ops);
-- CREATE INDEX   (1min47)

SELECT pg_size_pretty(pg_relation_size('idx_doc_hnsw'));
-- 195 MB

EXPLAIN (ANALYZE, COSTS OFF)
SELECT id FROM documentos
ORDER BY embedding <=> (SELECT embedding FROM documentos WHERE id=42)
LIMIT 5;
-- -> Index Scan using idx_doc_hnsw on documentos
-- Execution Time: 15.864 ms

SELECT id, round((embedding <=>
  (SELECT embedding FROM documentos WHERE id=42))::numeric,4) dist
FROM documentos
ORDER BY embedding <=> (SELECT embedding FROM documentos WHERE id=42)
LIMIT 5;
-- 42 | 0.0000   27204 | 0.7542   87456 | 0.7836
-- 80316 | 0.8088   56137 | 0.8096

SHOW hnsw.ef_search;
-- 40
```

## Cena 9 — IVFFlat: o outro índice, e halfvec
IVFFlat divide os vetores em listas (clusters) e busca só nas
listas mais próximas: build em 5,7 s contra 1min47 do HNSW, índice
de 157 MB e consulta de 4,3 ms — mas precisa de dados na tabela
antes de criar (as listas nascem dos dados existentes; tabela vazia
gera índice inútil) e o recall depende de `ivfflat.probes` (quantas
listas visitar; padrão 1). Regra prática: HNSW para recall e
consulta, IVFFlat para build rápido e menos memória. E quando o
vetor é grande, `halfvec` guarda cada número em 2 bytes em vez de
4: metade do espaço, perda mínima de precisão.

```sql
CREATE INDEX idx_doc_ivf ON documentos
  USING ivfflat (embedding vector_cosine_ops) WITH (lists = 100);
-- CREATE INDEX   (5,7 s)

SELECT pg_size_pretty(pg_relation_size('idx_doc_ivf'));
-- 157 MB

DROP INDEX idx_doc_hnsw;
EXPLAIN (ANALYZE, COSTS OFF)
SELECT id FROM documentos
ORDER BY embedding <=> (SELECT embedding FROM documentos WHERE id=42)
LIMIT 5;
-- -> Index Scan using idx_doc_ivf on documentos
-- Execution Time: 4.307 ms

SET ivfflat.probes = 10;  -- visita 10 listas: mais recall, mais tempo

SELECT pg_column_size('[0.1,0.2,0.3]'::vector(3))   AS vector_bytes,
       pg_column_size('[0.1,0.2,0.3]'::halfvec(3))  AS halfvec_bytes;
-- 20 | 14
```

## Cena 10 — RAG: a ponte com IA, exercício e fechamento do módulo
RAG (retrieval-augmented generation) é isto: quebrar documentos em
trechos (chunks), guardar o embedding de cada trecho e, na
pergunta, recuperar os trechos mais parecidos para entregar de
contexto ao modelo de linguagem — que responde citando a sua base,
não a memória dele. A recuperação é a mesma consulta da Cena 4.
Busca híbrida de verdade combina isto com o full-text do ep. 13
(palavra exata + significado). Fecha o Módulo 4: JSONB, busca
textual e vetores — recursos que só o Postgres tem, sem serviço
externo de busca.

```sql
CREATE TABLE manual_chunks (id int PRIMARY KEY, trecho text, embedding vector(8));
INSERT INTO manual_chunks VALUES
 (1,'Para jogar com baixa latencia, prefira teclado mecanico e monitor de alta taxa.',
    '[0.95,0.10,0.20,0.10,0.60,0.70,0.80,0.10]'),
 (2,'A cadeira ergonomica deve ser ajustada com apoio lombar na altura da cintura.',
    '[0.05,0.90,0.98,0.01,0.01,0.05,0.01,0.05]'),
 (3,'Reunioes online pedem webcam em alta definicao e microfone proximo da boca.',
    '[0.05,0.95,0.10,0.70,0.95,0.01,0.30,0.30]'),
 (4,'Headset sem fio: carregue a bateria antes de sessoes longas de jogo.',
    '[0.90,0.10,0.40,0.98,0.05,0.01,0.01,0.60]');

SELECT id, trecho,
  round((1-(embedding <=> '[0.95,0.10,0.30,0.60,0.40,0.50,0.60,0.20]'))::numeric,3) sim
FROM manual_chunks
ORDER BY embedding <=> '[0.95,0.10,0.30,0.60,0.40,0.50,0.60,0.20]'
LIMIT 2;
-- 1 | Para jogar com baixa latencia... | 0.918
-- 4 | Headset sem fio: carregue...     | 0.759
```

- Exercício: monte o vetor da pergunta "quero trabalhar de casa com
  conforto" nas 8 dimensões da Cena 3 e veja o top 3; depois troque
  `<=>` por `<->` na busca do setup gamer e explique por que a
  ordem muda (ou não). Bônus: crie o índice HNSW em `produtos` e
  confira no EXPLAIN por que o planejador ignora o índice numa
  tabela de 7 linhas.
- Ponte: "Fecha o Módulo 4: JSONB, busca textual e vetores. No
  Módulo 5 a conversa é produção — e começa por segurança: quem pode
  ver o quê, com roles e Row Level Security no Episódio 15."

## Prompt de foco (NotebookLM)
Mostre o SQL e as saídas completas na tela em pelo menos 70% dos
slides: a revisão com o full-text devolvendo zero para "cadeira
confortavel" e o trigram colocando o teclado ABNT2 (0,632) na frente
da cadeira (0,421), a imagem postgres:19 sem a extensão vector e a
troca para pgvector/pgvector:pg19 com CREATE EXTENSION, a tabela de
produtos com embedding vector(8) e as dimensões nomeadas, a busca do
setup para jogar devolvendo headset 0,775, teclado mecânico 0,767 e
monitor 0,760 sem nenhuma dessas palavras na pergunta, a cadeira
acertando com 0,992, os operadores <->, <=> e <#> com [1,1] e [2,2]
tendo cosseno 0 e L2 1,414, o filtro de preço tirando o monitor do
top 3, os 100 mil vetores de 384 dimensões ocupando 158 MB com
Parallel Seq Scan de 272 ms, o HNSW com build de 1min47, índice de
195 MB e consulta de 15,9 ms devolvendo os mesmos 5 vizinhos, o
IVFFlat com build de 5,7 s, 157 MB e 4,3 ms, halfvec cortando os
bytes, e o RAG recuperando os trechos do manual com 0,918 e 0,759.
Formato Explicativo, estilo Clássico, revisar notas ligado.
