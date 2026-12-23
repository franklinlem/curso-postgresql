# Código — Episódio 10: EXPLAIN ANALYZE: lendo o plano de execução

Testado no frank-note (PostgreSQL 19.0, banco `loja` no estado final do
episódio 9: `pedidos_historico` com 1 milhão de linhas e os índices do
ep. 9, loja original intacta). Módulo 3, Performance. Hoje a gente não
cria índice no escuro: aprende a ler o plano, achar onde o tempo vai e
corrigir a query lenta ao vivo. Estado final: `clientes_historico`
(50 mil clientes de demonstração, com PK), índices novos
`idx_hist_cliente_data` e `idx_hist_criado_id` em `pedidos_historico`
(244 MB no total com índices) — base do episódio 11 (VACUUM e
manutenção). Tempos variam por máquina e por cache; os abaixo são os
reais desta gravação de teste. No PostgreSQL 19 o `rows` real aparece
com decimal (`rows=13.00`) porque é média por loop.

## Cena 1 — Revisão do exercício do episódio 9
Índice para "pedidos de um cliente num período". Antes, o composto do
ep. 9 já atendia pulando a coluna `status` (skip scan implícito no
Index Cond); o índice dedicado `(cliente_id, criado_em DESC)` é mais
estreito e mais rápido. Lição: meça antes de criar — às vezes o índice
que você já tem resolve.

```sql
EXPLAIN (ANALYZE, BUFFERS)
SELECT * FROM pedidos_historico
WHERE cliente_id = 12345 AND criado_em >= now() - interval '6 months';
-- Index Scan using idx_hist_cliente_status_data
--   Index Cond: ((cliente_id = 12345) AND (criado_em >= ...))
--   Buffers: shared hit=8 read=5
-- Execution Time: 0.256 ms

CREATE INDEX idx_hist_cliente_data
  ON pedidos_historico (cliente_id, criado_em DESC);
ANALYZE pedidos_historico;

EXPLAIN (ANALYZE, BUFFERS)
SELECT * FROM pedidos_historico
WHERE cliente_id = 12345 AND criado_em >= now() - interval '6 months';
-- Index Scan using idx_hist_cliente_data (rows=2.00)
--   Buffers: shared hit=2 read=3
-- Execution Time: 0.123 ms
```

## Cena 2 — Anatomia do plano: EXPLAIN x EXPLAIN ANALYZE
`EXPLAIN` sozinho mostra a estimativa do planejador sem executar:
`cost=início..total` (unidade arbitrária, não é ms), `rows` estimado e
`width` (bytes por linha). `EXPLAIN ANALYZE` executa de verdade e
acrescenta `actual time`, `rows` real, `loops` e, com `BUFFERS`,
quantas páginas de 8 kB foram tocadas (`shared hit` = cache,
`read` = disco). Leia de dentro para fora, do nó mais indentado para
cima; o tempo de um nó inclui os filhos. Atenção: ANALYZE executa —
num UPDATE/DELETE ele altera dados; envolva em transação com ROLLBACK.

```sql
EXPLAIN SELECT * FROM pedidos_historico WHERE cliente_id = 12345;
-- Bitmap Heap Scan (cost=4.58..82.31 rows=20 width=61)
--   Recheck Cond: (cliente_id = 12345)
--   -> Bitmap Index Scan on idx_hist_cliente_data (cost=0.00..4.58 rows=20)
--        Index Cond: (cliente_id = 12345)

EXPLAIN (ANALYZE, BUFFERS)
SELECT * FROM pedidos_historico WHERE cliente_id = 12345;
-- Bitmap Heap Scan (cost=4.58..82.31 rows=20 width=61)
--                  (actual time=0.184..0.509 rows=13.00 loops=1)
--   Heap Blocks: exact=13
--   Buffers: shared hit=7 read=9
--   -> Bitmap Index Scan ... (actual time=0.027..0.027 rows=13.00)
-- Planning Time: 0.210 ms
-- Execution Time: 0.548 ms
```

## Cena 3 — Os quatro scans
Seq Scan varre a tabela (ótimo quando você quer boa parte dela, como
num relatório por status). Index Scan busca linha a linha pelo índice.
Bitmap junta os endereços primeiro e lê a heap em ordem física —
meio-termo para dezenas/centenas de linhas. Index Only Scan nem toca a
heap, se todas as colunas estão no índice e o mapa de visibilidade
está atualizado pelo VACUUM (`Heap Fetches: 0` prova).

```sql
-- relatório que lê a tabela toda: Parallel Seq Scan é a escolha certa
EXPLAIN (ANALYZE, BUFFERS)
SELECT status, count(*), sum(total) FROM pedidos_historico GROUP BY status;
-- Finalize GroupAggregate -> Gather Merge -> Partial HashAggregate
--   -> Parallel Seq Scan (rows=333333.33 loops=3)
-- Execution Time: 361.920 ms

VACUUM pedidos_historico;
EXPLAIN (ANALYZE, BUFFERS)
SELECT cliente_id FROM pedidos_historico WHERE cliente_id = 12345;
-- Index Only Scan using idx_hist_cliente (rows=13.00)
--   Heap Fetches: 0
--   Buffers: shared hit=2 read=2
-- Execution Time: 0.493 ms
```

## Cena 4 — Estimado x real: quando o planejador erra
Compare `rows=` estimado com `rows=` real em cada nó. Erro de 10x ou
mais muda o plano inteiro. Aqui as duas condições são correlacionadas
(todo VIP tem `id % 1000 = 0`, por construção do ep. 9), mas o
planejador assume independência e estima 3–6 linhas; o real é 1.000.
Correções: estatísticas estendidas (`CREATE STATISTICS`), reescrever
a consulta, ou aceitar — o plano ainda foi razoável.

```sql
EXPLAIN (ANALYZE, BUFFERS)
SELECT count(*) FROM pedidos_historico
WHERE tags @> ARRAY['vip'] AND id % 1000 = 0;
-- Aggregate (rows=1)
--   -> Bitmap Heap Scan (cost=152.26..2385.49 rows=3)
--                       (actual time=0.427..3.775 rows=1000.00)
--        Recheck Cond: (tags @> '{vip}')
--        Filter: ((id % 1000) = 0)
--        -> Bitmap Index Scan on idx_hist_tags_gin (rows=700)
--             (actual time=0.237..0.237 rows=1000.00)
-- Execution Time: 3.924 ms
```

## Cena 5 — Joins no plano
Criamos a dimensão de clientes do histórico. Relatório por UF lê
milhões de linhas: Hash Join + HashAggregate paralelo. Um cliente só:
Nested Loop com Index Scan dos dois lados. Merge Join aparece quando
os dois lados já vêm ordenados pela chave. O tipo de join não é bom ou
ruim em si — depende de quantas linhas cada lado entrega.

```sql
CREATE TABLE clientes_historico AS
SELECT g AS id, 'Cliente ' || g AS nome,
       (ARRAY['SP','RJ','MG','PR','RS'])[1 + g % 5] AS uf
FROM generate_series(1, 50000) g;
ALTER TABLE clientes_historico ADD PRIMARY KEY (id);
ANALYZE clientes_historico;

EXPLAIN (ANALYZE, BUFFERS)
SELECT c.uf, count(*) pedidos, sum(h.total) receita
FROM pedidos_historico h
JOIN clientes_historico c ON c.id = h.cliente_id
WHERE h.status = 'pago'
GROUP BY c.uf ORDER BY receita DESC;
-- Sort -> Finalize GroupAggregate -> Gather Merge
--   -> Partial HashAggregate -> Hash Join (rows=179815.67 loops=3)
--        -> Parallel Seq Scan on pedidos_historico h (Filter: status='pago')
--        -> Hash -> Seq Scan on clientes_historico c
-- Execution Time: 467.515 ms

EXPLAIN (ANALYZE, BUFFERS)
SELECT c.nome, h.id, h.total, h.criado_em
FROM clientes_historico c
JOIN pedidos_historico h ON h.cliente_id = c.id
WHERE c.id = 12345
ORDER BY h.criado_em DESC;
-- Sort -> Nested Loop (rows=13.00)
--   -> Index Scan using clientes_historico_pkey (rows=1.00)
--   -> Bitmap Heap Scan on pedidos_historico h (rows=13.00)
-- Execution Time: 0.201 ms
```

## Cena 6 — Caçando a query lenta: subquery correlacionada
"Pendentes por cliente de SP" com subquery no SELECT: o plano entrega
o crime — `SubPlan` com `loops=10000`, uma busca por cliente (o famoso
N+1 dentro do banco). Reescrevendo como LEFT JOIN + GROUP BY, o
PostgreSQL resolve em uma passada. Regra de leitura: nó rápido com
`loops` gigante costuma ser o gargalo.

```sql
EXPLAIN (ANALYZE, BUFFERS)
SELECT c.id, c.nome,
       (SELECT count(*) FROM pedidos_historico h
        WHERE h.cliente_id = c.id AND h.status = 'pendente') pendentes
FROM clientes_historico c WHERE c.uf = 'SP';
-- Seq Scan on clientes_historico c (rows=10000.00)
--   SubPlan expr_1
--     -> Aggregate (actual time=0.014..0.014 rows=1.00 loops=10000)
--          -> Index Only Scan using idx_hist_cliente_status_data
--               (rows=0.39 loops=10000)  Heap Fetches: 0
-- Execution Time: 159.638 ms

EXPLAIN (ANALYZE, BUFFERS)
SELECT c.id, c.nome, count(h.id) pendentes
FROM clientes_historico c
LEFT JOIN pedidos_historico h
  ON h.cliente_id = c.id AND h.status = 'pendente'
WHERE c.uf = 'SP'
GROUP BY c.id, c.nome;
-- HashAggregate (rows=10000.00)
--   -> Hash Right Join -> Bitmap Heap Scan (status='pendente', rows=19984)
-- Execution Time: 94.455 ms
```

## Cena 7 — O cast que mata o índice
Comparar `cliente_id::text = '12345'` transforma a coluna: nenhum
índice em `cliente_id` serve, e o plano vira Parallel Seq Scan de
1 milhão de linhas para achar 13. O mesmo vale para função na coluna
sem índice de expressão (ep. 9) e para tipo errado vindo da aplicação
(string onde a coluna é bigint). Sem o cast: 0,3 ms.

```sql
EXPLAIN (ANALYZE, BUFFERS)
SELECT * FROM pedidos_historico WHERE cliente_id::text = '12345';
-- Gather (rows=13.00)
--   -> Parallel Seq Scan (rows=4.33 loops=3)
--        Filter: ((cliente_id)::text = '12345')
--        Rows Removed by Filter: 333329
--        Buffers: shared hit=13833
-- Execution Time: 163.696 ms

EXPLAIN (ANALYZE, BUFFERS)
SELECT * FROM pedidos_historico WHERE cliente_id = 12345;
-- Bitmap Heap Scan (rows=13.00)  Buffers: shared hit=14 read=2
-- Execution Time: 0.308 ms
```

## Cena 8 — Paginação: OFFSET profundo x keyset
`LIMIT 10 OFFSET 500000` obriga o banco a produzir e descartar
500 mil linhas: mesmo com índice de ordenação, são 500 mil entradas
lidas e ~500 mil buffers. Paginação por chave (keyset) guarda o último
`(criado_em, id)` da página anterior e salta direto: 13 buffers.
É assim que API séria pagina feed infinito.

```sql
CREATE INDEX idx_hist_criado_id
  ON pedidos_historico (criado_em DESC, id DESC);
ANALYZE pedidos_historico;

EXPLAIN (ANALYZE, BUFFERS)
SELECT id, cliente_id, total, criado_em FROM pedidos_historico
ORDER BY criado_em DESC, id DESC LIMIT 10 OFFSET 500000;
-- Limit (rows=10.00)
--   -> Index Scan using idx_hist_criado_id (rows=500010.00)
--        Buffers: shared hit=498536 read=3343
-- Execution Time: 520.467 ms

-- última linha da página anterior (guardada pela aplicação):
-- criado_em = 2025-06-23 02:16:13.538344+00, id = 356860
EXPLAIN (ANALYZE, BUFFERS)
SELECT id, cliente_id, total, criado_em FROM pedidos_historico
WHERE (criado_em, id) < ('2025-06-23 02:16:13.538344+00', 356860)
ORDER BY criado_em DESC, id DESC LIMIT 10;
-- Limit (rows=10.00)
--   -> Index Scan using idx_hist_criado_id
--        Index Cond: (ROW(criado_em, id) < ROW(...))
--        Buffers: shared hit=12 read=1
-- Execution Time: 0.288 ms
```

## Cena 9 — ANALYZE e estatísticas
O planejador decide com estatísticas de `pg_stats`: valores mais
comuns, `n_distinct`, correlação física. Depois de carga grande, sem
ANALYZE ele chuta: inserimos 200 mil pedidos de um cliente novo e a
estimativa continuou 25 linhas; após ANALYZE, 197.200 — e o plano
muda de família. O autovacuum roda ANALYZE sozinho, mas após importação
em massa, rode na mão. (Demo em transação com ROLLBACK; o ANALYZE
final restaura as estatísticas do estado real.)

```sql
SELECT attname, n_distinct, correlation, most_common_vals, most_common_freqs
FROM pg_stats
WHERE tablename = 'pedidos_historico' AND attname IN ('status','cliente_id');
-- status     | 4     | 0.477 | {pago,enviado,pendente,cancelado}
--            |       |       | freqs {0.536,0.432,0.019,0.013}
-- cliente_id | 48798 | -0.002| ...

BEGIN;
INSERT INTO pedidos_historico
SELECT 2000000 + g, 99999, 'pendente', now(), 100, ARRAY['normal']
FROM generate_series(1, 200000) g;

EXPLAIN SELECT * FROM pedidos_historico WHERE cliente_id = 99999;
-- Bitmap Heap Scan (cost=4.62..101.75 rows=25)   <- estatística velha

ANALYZE pedidos_historico;
EXPLAIN SELECT * FROM pedidos_historico WHERE cliente_id = 99999;
-- Bitmap Heap Scan (cost=2272.73..18570.73 rows=197200)  <- agora sabe

ROLLBACK;
ANALYZE pedidos_historico;
SELECT count(*) FROM pedidos_historico;  -- 1000000, estado preservado
```

## Cena 10 — Exercício e ponte
- Exercício: pegue a consulta de pendentes por cliente da Cena 6 e
  rode com `EXPLAIN (ANALYZE, BUFFERS)` filtrando `uf = 'RJ'`; depois
  crie um índice em `clientes_historico (uf)` e compare buffers e
  tempo. O índice ajudou ou o Seq Scan já era o certo? Confira o uso
  em `pg_stat_user_indexes`.
- Ponte: "Hoje a gente leu o plano e corrigiu a query. No Episódio 11,
  o outro lado da performance: VACUUM, autovacuum e o banco que incha
  com tuplas mortas do MVCC."

## Prompt de foco (NotebookLM)
Mostre o SQL e os planos completos na tela em pelo menos 70% dos
slides: a revisão com idx_hist_cliente_data (0,256 ms para 0,123 ms),
EXPLAIN estimado (cost=4.58..82.31 rows=20) contra EXPLAIN ANALYZE
real (rows=13.00, Buffers, Execution Time 0,548 ms), os quatro scans
com Index Only Scan e Heap Fetches: 0, o erro de estimativa por
correlação (rows=3 estimado, 1000 real), Hash Join do relatório por UF
(467 ms) contra Nested Loop de um cliente (0,201 ms), a subquery
correlacionada com loops=10000 (159 ms) reescrita como LEFT JOIN
(94 ms), o cast cliente_id::text virando Parallel Seq Scan de 163 ms
contra 0,308 ms, OFFSET 500000 com 498 mil buffers (520 ms) contra
keyset com 13 buffers (0,288 ms) e o ANALYZE mudando a estimativa de
25 para 197.200 linhas. Formato Explicativo, estilo Clássico, revisar
notas ligado.
