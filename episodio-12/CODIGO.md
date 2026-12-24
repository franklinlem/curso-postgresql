# Código — Episódio 12: JSONB, documento dentro do relacional

Testado no frank-note (PostgreSQL 19.0, banco `loja` no estado final do
episódio 11: `pedidos_historico` com 1 milhão de linhas,
`clientes_historico` com 50 mil, loja original intacta). Abre o
Módulo 4, Recursos que só o Postgres tem. Cada produto da loja tem
atributos diferentes — teclado tem switch, monitor tem Hz, cadeira tem
material — e criar uma coluna para cada um viraria bagunça. JSONB guarda
esse documento dentro da linha, com operadores e índice próprios, sem
abandonar o relacional. Estado final: `produtos.atributos` (jsonb)
preenchido nos 7 produtos (mouse com dpi atualizado para 24000),
índice GIN `idx_produtos_atributos_gin`, constraint
`produtos_atributos_objeto` exigindo objeto com `marca`, tabelas de
demonstração removidas e loja intacta — base do episódio 13 (busca
textual). Tempos e tamanhos variam por máquina; os abaixo são os reais
desta gravação de teste.

## Cena 1 — Revisão do exercício do episódio 11
Tabela de 100 mil linhas, 30 mil atualizadas, nenhum VACUUM manual. O
limiar do autovacuum é 50 + 0,2 × 100.000 = 20.050 tuplas mortas;
30 mil passa do limiar, então ele acorda sozinho no próximo ciclo
(naptime padrão de 1 minuto) e limpa: `n_dead_tup` caiu de 30.000 para
0 em cerca de 30 segundos nesta máquina, `autovacuum_count` foi a 1.
Com `autovacuum_vacuum_scale_factor = 0.05` o limiar cairia para
5.050 e a limpeza seria mais frequente — o exercício de comparar fica
como prática.

```sql
CREATE TABLE autovac_demo AS
SELECT g AS id, 'pendente'::text AS status, repeat('x', 80) AS payload
FROM generate_series(1, 100000) g;
ALTER TABLE autovac_demo ADD PRIMARY KEY (id);
ANALYZE autovac_demo;

SELECT 50 + 0.2 * 100000 AS limiar_mortas;
-- 20050

UPDATE autovac_demo SET status = 'pago' WHERE id <= 30000;
-- UPDATE 30000

SELECT n_live_tup, n_dead_tup, last_autovacuum, autovacuum_count
FROM pg_stat_user_tables WHERE relname = 'autovac_demo';
-- logo após: 100000 | 30000 | (vazio) | 0
-- ~30 s depois, sem VACUUM manual:
-- 100000 | 0 | 2026-12-24 19:37:48+00 | 1

DROP TABLE autovac_demo;
```

## Cena 2 — json x jsonb: texto guardado x documento binário
`json` guarda o texto como veio: chave duplicada, espaços e ordem são
preservados — e quase nenhum operador funciona nele. `jsonb` guarda o
documento já interpretado, em formato binário: chave duplicada fica só
com a última, espaços somem, a ordem das chaves não é a original. Em
troca, ganha operadores de busca, contenção e índice GIN. Regra
prática: jsonb quase sempre; json só para arquivar o documento
original byte a byte.

```sql
SELECT '{"a":1,"a":2, "b":  3}'::json  AS json,
       '{"a":1,"a":2, "b":  3}'::jsonb AS jsonb;
-- json : {"a":1,"a":2, "b":  3}   <- texto intacto
-- jsonb: {"a": 2, "b": 3}         <- duplicada resolvida, sem espaços

SELECT '{"z":1,"a":2}'::jsonb;
-- {"a": 2, "z": 1}   <- ordem não é preservada

SELECT '{"a":1}'::json @> '{"a":1}'::json;
-- ERROR: operator does not exist: json @> json
```

## Cena 3 — Atributos flexíveis em produtos
Uma coluna `atributos jsonb` com padrão `'{}'` e cada produto ganha só
as chaves que fazem sentido para ele: o que é comum e consultado sempre
(nome, preço, estoque, categoria) continua coluna de verdade; o que
varia por produto vai para o documento. É esse o desenho certo —
JSONB complementa o relacional, não substitui.

```sql
ALTER TABLE produtos
  ADD COLUMN atributos jsonb NOT NULL DEFAULT '{}'::jsonb;

UPDATE produtos SET atributos = CASE id
 WHEN 1 THEN '{"marca":"KeyPro","cor":"preto","switch":"red","sem_fio":false,"garantia_meses":24}'::jsonb
 WHEN 2 THEN '{"marca":"KeyPro","cor":"preto","sem_fio":true,"dpi":16000,"garantia_meses":12}'::jsonb
 WHEN 3 THEN '{"marca":"ViewMax","cor":"preto","polegadas":27,"resolucao":"2560x1440","hz":165,"garantia_meses":36}'::jsonb
 WHEN 4 THEN '{"marca":"ErgoSit","cor":"cinza","material":"mesh","garantia_meses":60}'::jsonb
 WHEN 5 THEN '{"marca":"SoundPlay","cor":"preto","sem_fio":true,"microfone":true,"garantia_meses":12}'::jsonb
 WHEN 6 THEN '{"marca":"ViewMax","cor":"preto","resolucao":"1920x1080","fps":30,"garantia_meses":12}'::jsonb
 WHEN 7 THEN '{"marca":"KeyPro","cor":"branco","layout":"ABNT2","sem_fio":false,"garantia_meses":12}'::jsonb
END;
-- UPDATE 7

SELECT id, nome, atributos FROM produtos ORDER BY id;
-- 1 | Teclado mecânico   | {"cor": "preto", "marca": "KeyPro", "switch": "red", "sem_fio": false, "garantia_meses": 24}
-- 2 | Mouse sem fio      | {"cor": "preto", "dpi": 16000, "marca": "KeyPro", "sem_fio": true, "garantia_meses": 12}
-- 3 | Monitor 27 pol     | {"hz": 165, "cor": "preto", "marca": "ViewMax", "polegadas": 27, "resolucao": "2560x1440", "garantia_meses": 36}
-- 4 | Cadeira ergonômica | {"cor": "cinza", "marca": "ErgoSit", "material": "mesh", "garantia_meses": 60}
-- 5 | Headset gamer      | {"cor": "preto", "marca": "SoundPlay", "sem_fio": true, "microfone": true, "garantia_meses": 12}
-- 6 | Webcam HD          | {"cor": "preto", "fps": 30, "marca": "ViewMax", "resolucao": "1920x1080", "garantia_meses": 12}
-- 7 | Teclado ABNT2      | {"cor": "branco", "marca": "KeyPro", "layout": "ABNT2", "sem_fio": false, "garantia_meses": 12}
```

## Cena 4 — Extrair valor: ->, ->> e o cast que importa
`->` devolve jsonb (com aspas, se for texto); `->>` devolve texto.
Para documento aninhado, `#>` e `#>>` recebem o caminho como array.
Chave que não existe devolve NULL, sem erro — flexível, mas exige
cuidado. E a armadilha clássica: `->>` sempre devolve texto, então
comparar garantia como texto diz que '9' é maior que '12'. Número se
compara depois do cast para int.

```sql
SELECT nome, atributos->'marca'  AS marca_json,
             atributos->>'marca' AS marca_texto,
             atributos->>'garantia_meses'        AS garantia_texto,
             (atributos->>'garantia_meses')::int AS garantia_int
FROM produtos ORDER BY id LIMIT 3;
-- Teclado mecânico | "KeyPro"  | KeyPro  | 24 | 24
-- Mouse sem fio    | "KeyPro"  | KeyPro  | 12 | 12
-- Monitor 27 pol   | "ViewMax" | ViewMax | 36 | 36

SELECT nome FROM produtos
WHERE (atributos->>'garantia_meses')::int >= 24 ORDER BY id;
-- Teclado mecânico / Monitor 27 pol / Cadeira ergonômica

SELECT '{"a":{"b":{"c":42}}}'::jsonb #>  '{a,b}'   AS aninhado,
       '{"a":{"b":{"c":42}}}'::jsonb #>> '{a,b,c}' AS valor;
-- {"c": 42} | 42

SELECT nome, atributos->>'dpi' AS dpi FROM produtos ORDER BY id;
-- só o Mouse sem fio tem dpi (16000); os demais: NULL, sem erro

SELECT '9' > '12' AS texto, 9 > 12 AS numero;
-- t | f   <- como texto, '9' vence; por isso o cast
```

## Cena 5 — Contenção e existência: @>, ?, ?|, ?&
`@>` pergunta "o documento contém este pedaço?" — é o operador de
busca do JSONB e o que o índice GIN acelera. `?` testa se a chave
existe, `?|` qualquer uma da lista, `?&` todas. Para condições dentro
do documento, o jsonpath (`@?`) expressa filtro sem extrair campo a
campo.

```sql
SELECT nome FROM produtos WHERE atributos @> '{"marca":"KeyPro"}' ORDER BY id;
-- Teclado mecânico / Mouse sem fio / Teclado ABNT2

SELECT nome FROM produtos WHERE atributos @> '{"sem_fio":true}' ORDER BY id;
-- Mouse sem fio / Headset gamer

SELECT nome FROM produtos WHERE atributos ? 'dpi';
-- Mouse sem fio

SELECT nome FROM produtos WHERE atributos ?| array['dpi','hz','fps'] ORDER BY id;
-- Mouse sem fio / Monitor 27 pol / Webcam HD

SELECT nome FROM produtos WHERE atributos ?& array['marca','garantia_meses'] ORDER BY id;
-- os 7 produtos

SELECT nome FROM produtos
WHERE atributos @? '$.garantia_meses ? (@ >= 24)' ORDER BY id;
-- Teclado mecânico / Monitor 27 pol / Cadeira ergonômica
```

## Cena 6 — Atualizar o documento: ||, jsonb_set e -
Documento também se atualiza sem reescrever tudo: `||` mescla (chave
nova entra, existente é sobrescrita), `jsonb_set` grava num caminho e
`-` remove a chave. Repare que o trigger do episódio 7 continua
valendo: `atualizado_em` foi tocado no UPDATE do documento.

```sql
UPDATE produtos SET atributos = atributos || '{"promocao":true}'::jsonb
WHERE id = 2 RETURNING nome, atributos;
-- Mouse sem fio | {..., "promocao": true, "garantia_meses": 12}

UPDATE produtos SET atributos = jsonb_set(atributos, '{dpi}', '24000')
WHERE id = 2 RETURNING nome, atributos->>'dpi' AS dpi;
-- Mouse sem fio | 24000

UPDATE produtos SET atributos = atributos - 'promocao'
WHERE id = 2 RETURNING nome, atributos;
-- Mouse sem fio | {"cor": "preto", "dpi": 24000, "marca": "KeyPro",
--                  "sem_fio": true, "garantia_meses": 12}

SELECT nome, atualizado_em FROM produtos WHERE id = 2;
-- Mouse sem fio | 2026-12-24 19:39:20+00  <- trigger do ep. 7
```

## Cena 7 — Índice GIN: busca dentro do documento em escala
Em 7 produtos qualquer busca é instantânea; o teste honesto é em
200 mil documentos. Sem índice, Seq Scan filtrando 190 mil linhas
(72 ms). Com GIN, Bitmap Index Scan (15 ms) — e repare qual índice o
planejador escolheu: o `jsonb_path_ops`, menor (1456 kB contra
2336 kB do GIN padrão), porque ele só indexa o caminho completo e é
feito para `@>`. O GIN padrão também atende `?`, `?|` e `?&`; se a
busca é só contenção, path_ops é menor e mais rápido. Na loja, o
índice fica criado em `produtos.atributos` para crescer com ela.

```sql
CREATE TABLE eventos_jsonb AS
SELECT g AS id,
  jsonb_build_object('tipo', (array['clique','compra','login','erro'])[1 + g % 4],
                     'uf',   (array['SP','RJ','MG','BA','RS'])[1 + g % 5],
                     'valor', g % 500,
                     'vip',   g % 1000 = 0) AS payload
FROM generate_series(1, 200000) g;
ANALYZE eventos_jsonb;

EXPLAIN (ANALYZE, BUFFERS)
SELECT count(*) FROM eventos_jsonb
WHERE payload @> '{"tipo":"compra","uf":"SP"}';
-- Seq Scan on eventos_jsonb (rows=10000.00)
--   Filter: (payload @> '{"uf": "SP", "tipo": "compra"}'::jsonb)
--   Rows Removed by Filter: 190000
-- Execution Time: 72.443 ms

CREATE INDEX idx_eventos_payload_gin     ON eventos_jsonb USING gin (payload);
CREATE INDEX idx_eventos_payload_pathops ON eventos_jsonb USING gin (payload jsonb_path_ops);
ANALYZE eventos_jsonb;

EXPLAIN (ANALYZE, BUFFERS)
SELECT count(*) FROM eventos_jsonb
WHERE payload @> '{"tipo":"compra","uf":"SP"}';
-- Bitmap Heap Scan on eventos_jsonb (rows=10000.00)
--   -> Bitmap Index Scan on idx_eventos_payload_pathops
-- Execution Time: 14.783 ms

SELECT indexrelname, pg_size_pretty(pg_relation_size(indexrelid))
FROM pg_stat_user_indexes WHERE relname = 'eventos_jsonb';
-- idx_eventos_payload_gin     | 2336 kB
-- idx_eventos_payload_pathops | 1456 kB

CREATE INDEX idx_produtos_atributos_gin ON produtos USING gin (atributos);
DROP TABLE eventos_jsonb;
```

## Cena 8 — Agregar documento: GROUP BY, jsonb_each, jsonb_agg
Documento não é só filtro: dá para agrupar pela marca extraída,
explodir as chaves com `jsonb_each` para auditar quais atributos
existem de fato (13 chaves distintas, só 3 em todos os produtos) e
montar documento de volta com `jsonb_agg`/`jsonb_object_agg` — útil
para entregar JSON pronto para a API do episódio 17.

```sql
SELECT atributos->>'marca' AS marca, count(*) AS produtos,
       avg((atributos->>'garantia_meses')::int) AS garantia_media
FROM produtos GROUP BY 1 ORDER BY 1;
-- ErgoSit   | 1 | 60
-- KeyPro    | 3 | 16
-- SoundPlay | 1 | 12
-- ViewMax   | 2 | 24

SELECT key, count(*) FROM produtos, jsonb_each(atributos)
GROUP BY key ORDER BY count DESC, key;
-- cor 7 | garantia_meses 7 | marca 7 | sem_fio 4 | resolucao 2
-- dpi 1 | fps 1 | hz 1 | layout 1 | material 1 | microfone 1
-- polegadas 1 | switch 1

SELECT jsonb_object_agg(id, nome) FROM produtos
WHERE atributos @> '{"marca":"KeyPro"}';
-- {"1": "Teclado mecânico", "2": "Mouse sem fio", "7": "Teclado ABNT2"}

SELECT jsonb_agg(nome ORDER BY nome) FROM produtos
WHERE atributos @> '{"sem_fio":true}';
-- ["Headset gamer", "Mouse sem fio"]
```

## Cena 9 — Quando NÃO usar: validação e o preço da flexibilidade
Flexibilidade sem regra vira bagunça: nada impede gravar um array no
lugar do objeto ou esquecer a marca. A constraint resolve o mínimo —
objeto com `marca` — e os dois INSERTs errados são barrados. Mas ela
não barra chave com typo: `garantia_mese` entrou ao lado de
`garantia_meses` sem reclamar (desfeito com ROLLBACK). Regra de bolso:
o que é obrigatório, filtrado sempre ou tem integridade com outra
tabela vira coluna; JSONB é para o atributo variável e opcional.
Atenção ao efeito colateral da constraint: INSERT novo em produtos
agora precisa trazer `marca` nos atributos.

```sql
ALTER TABLE produtos ADD CONSTRAINT produtos_atributos_objeto
  CHECK (jsonb_typeof(atributos) = 'object' AND atributos ? 'marca');

INSERT INTO produtos (nome, preco, estoque, categoria, atributos)
VALUES ('Teste', 10, 1, 'teste', '[1,2]');
-- ERROR: new row violates check constraint "produtos_atributos_objeto"

INSERT INTO produtos (nome, preco, estoque, categoria, atributos)
VALUES ('Teste', 10, 1, 'teste', '{"cor":"azul"}');
-- ERROR: new row violates check constraint "produtos_atributos_objeto"

BEGIN;
UPDATE produtos SET atributos = atributos || '{"garantia_mese":99}'
WHERE id = 1;
SELECT atributos FROM produtos WHERE id = 1;
-- {..., "garantia_mese": 99, "garantia_meses": 24}  <- typo passou
ROLLBACK;

SELECT (SELECT count(*) FROM pedidos_historico)  historico,
       (SELECT count(*) FROM clientes_historico) clientes_hist,
       (SELECT count(*) FROM produtos)           produtos;
-- 1000000 | 50000 | 7
```

## Cena 10 — Exercício e ponte
- Exercício: adicione o atributo `voltagem` só nos produtos que
  ligam na tomada (monitor, cadeira não, webcam USB não — decida e
  justifique), liste quem tem `voltagem` com `?`, e crie uma consulta
  com `@>` combinando marca e sem_fio. Depois tente gravar um produto
  sem marca e leia o erro da constraint.
- Ponte: "Documento dentro do relacional, com índice e validação.
  No Episódio 13, o Postgres aprende a buscar texto em português:
  full-text search e pg_trgm, inclusive com erro de digitação."

## Prompt de foco (NotebookLM)
Mostre o SQL e as saídas completas na tela em pelo menos 70% dos
slides: a revisão do autovacuum limpando 30 mil tuplas mortas sozinho
em ~30 segundos (limiar 20.050), json guardando o texto intacto com
chave duplicada contra jsonb resolvendo para {"a": 2, "b": 3} e o
erro de operador @> em json, a coluna atributos preenchida nos
7 produtos com chaves diferentes por produto, -> devolvendo "KeyPro"
com aspas contra ->> sem aspas, a armadilha '9' > '12' como texto e o
cast para int na garantia, contenção @> por marca e sem_fio, ?/?|/?&
e jsonpath @?, atualização com ||, jsonb_set (dpi 16000 para 24000) e
remoção com -, o GIN em 200 mil documentos derrubando o Seq Scan de
72 ms para 15 ms com jsonb_path_ops menor (1456 kB contra 2336 kB),
agregação por marca, jsonb_each revelando 13 chaves e jsonb_agg
montando documento, e a constraint barrando array e produto sem marca
mas deixando passar o typo garantia_mese. Formato Explicativo, estilo
Clássico, revisar notas ligado.
