# Código — Episódio 11: VACUUM, autovacuum e manutenção

Testado no frank-note (PostgreSQL 19.0, banco `loja` no estado final do
episódio 10: `pedidos_historico` com 1 milhão de linhas e índices,
`clientes_historico` com 50 mil, loja original intacta). Fecha o
Módulo 3, Performance. O MVCC do episódio 8 tem um preço: UPDATE e
DELETE não apagam a linha antiga, geram tupla morta. Hoje a gente vê o
banco inchar, o VACUUM reciclar o espaço, o autovacuum trabalhando
sozinho e os casos em que ele não dá conta. Estado final: índice novo
`idx_clientes_hist_uf`, tabelas do histórico com VACUUM ANALYZE feito
(`pedidos_historico` 225 MB, 0 tuplas mortas), tabela de demonstração
removida e loja intacta — base do episódio 12 (JSONB). Tempos e
tamanhos variam por máquina; os abaixo são os reais desta gravação de
teste.

## Cena 1 — Revisão do exercício do episódio 10
Índice em `clientes_historico (uf)` para a consulta de pendentes por
UF. Sem índice, Seq Scan filtrando 40 mil linhas; com índice, Bitmap
Index Scan. Mas repare: o grosso do tempo estava no lado do histórico
(pendentes), não no filtro de UF — índice ajuda onde dói, não onde a
gente imagina. Confira o uso em `pg_stat_user_indexes` (a estatística
demora alguns segundos para refletir; `idx_scan` saiu de 0 para 1).

```sql
EXPLAIN (ANALYZE, BUFFERS)
SELECT c.id, c.nome, count(h.id) pendentes
FROM clientes_historico c
LEFT JOIN pedidos_historico h
  ON h.cliente_id = c.id AND h.status = 'pendente'
WHERE c.uf = 'RJ'
GROUP BY c.id, c.nome;
-- HashAggregate (rows=10000.00)
--   -> Hash Right Join
--        -> Bitmap Heap Scan on pedidos_historico h (rows=19984.00)
--        -> Hash -> Seq Scan on clientes_historico c
--             Filter: (uf = 'RJ')  Rows Removed by Filter: 40000
-- Execution Time: 118.163 ms

CREATE INDEX idx_clientes_hist_uf ON clientes_historico (uf);
ANALYZE clientes_historico;

EXPLAIN (ANALYZE, BUFFERS)
SELECT c.id, c.nome, count(h.id) pendentes
FROM clientes_historico c
LEFT JOIN pedidos_historico h
  ON h.cliente_id = c.id AND h.status = 'pendente'
WHERE c.uf = 'RJ'
GROUP BY c.id, c.nome;
-- HashAggregate (rows=10000.00)
--   -> Hash Right Join
--        -> Bitmap Heap Scan on pedidos_historico h (rows=19984.00)
--        -> Hash -> Bitmap Heap Scan on clientes_historico c
--             -> Bitmap Index Scan on idx_clientes_hist_uf
-- Execution Time: 42.404 ms

SELECT indexrelname, idx_scan,
       pg_size_pretty(pg_relation_size(indexrelid)) tamanho
FROM pg_stat_user_indexes WHERE relname = 'clientes_historico';
-- clientes_historico_pkey | 9 | 1112 kB
-- idx_clientes_hist_uf    | 1 | 360 kB
```

## Cena 2 — UPDATE não apaga: tuplas mortas e bloat
No MVCC, UPDATE grava uma versão nova da linha e marca a antiga como
morta — é assim que outra transação ainda enxerga a versão anterior
(ep. 8). Sem limpeza, a tabela incha (bloat): aqui, atualizar metade
de 200 mil linhas fez a heap ir de 31 MB para 45 MB e deixou 100 mil
tuplas mortas. `pg_stat_user_tables` é o painel: `n_live_tup` e
`n_dead_tup` são estimativas, não contagem exata. E o Index Only Scan
passou a buscar na heap (`Heap Fetches: 1828`), porque o mapa de
visibilidade ficou desatualizado.

```sql
CREATE TABLE manutencao_demo AS
SELECT g AS id, 'pendente'::text AS status,
       repeat('x', 100) AS payload, now() AS atualizado_em
FROM generate_series(1, 200000) g;
ALTER TABLE manutencao_demo ADD PRIMARY KEY (id);
CREATE INDEX idx_manut_status ON manutencao_demo (status);
ANALYZE manutencao_demo;

SELECT pg_size_pretty(pg_total_relation_size('manutencao_demo')) total,
       pg_size_pretty(pg_relation_size('manutencao_demo')) heap;
-- total 36 MB | heap 31 MB

UPDATE manutencao_demo
SET status = 'pago', atualizado_em = now()
WHERE id <= 100000;
-- UPDATE 100000

SELECT n_live_tup, n_dead_tup, n_tup_upd, n_tup_hot_upd
FROM pg_stat_user_tables WHERE relname = 'manutencao_demo';
-- 200000 | 100000 | 100000 | 0

SELECT pg_size_pretty(pg_total_relation_size('manutencao_demo')) total,
       pg_size_pretty(pg_relation_size('manutencao_demo')) heap;
-- total 53 MB | heap 45 MB   <- inchou sem entrar linha nova

EXPLAIN (ANALYZE, BUFFERS)
SELECT count(*) FROM manutencao_demo WHERE status = 'pago';
-- Index Only Scan using idx_manut_status (rows=100000.00)
--   Heap Fetches: 1828
--   Buffers: shared hit=3720
-- Execution Time: 25.471 ms
```

## Cena 3 — VACUUM: reciclar, não encolher
`VACUUM` remove as tuplas mortas e marca o espaço como reutilizável
dentro da própria tabela — o arquivo NÃO volta para o sistema
operacional (53 MB continuam 53 MB). Em troca, os próximos UPDATEs
reaproveitam as páginas livres em vez de crescer, o mapa de
visibilidade volta a valer (`Heap Fetches: 0`) e os buffers da mesma
consulta caem de 3720 para 82. `VACUUM (VERBOSE)` mostra o relatório:
tuplas removidas, páginas, índices limpos. VACUUM comum não trava a
tabela: leitura e escrita continuam durante ele.

```sql
VACUUM (VERBOSE, ANALYZE) manutencao_demo;
-- INFO: finished vacuuming "loja.public.manutencao_demo": index scans: 1
-- pages: 0 removed, 5722 remain, 3904 scanned (68.23% of total)
-- tuples: 100000 removed, 193145 remain,
--         0 are dead but not yet removable
-- visibility map: 3848 pages set all-visible
-- index "idx_manut_status": pages: 254 in total, 85 newly deleted
-- INFO: "manutencao_demo": scanned 5722 of 5722 pages,
--       containing 200000 live rows and 0 dead rows

SELECT n_live_tup, n_dead_tup, vacuum_count, autovacuum_count
FROM pg_stat_user_tables WHERE relname = 'manutencao_demo';
-- 200000 | 0 | 1 | 0

SELECT pg_size_pretty(pg_total_relation_size('manutencao_demo')) total;
-- 53 MB   <- mesmo tamanho: espaço reciclado, não devolvido

EXPLAIN (ANALYZE, BUFFERS)
SELECT count(*) FROM manutencao_demo WHERE status = 'pago';
-- Index Only Scan using idx_manut_status (rows=100000.00)
--   Heap Fetches: 0
--   Buffers: shared hit=82
-- Execution Time: 18.402 ms

-- atualizar de novo reaproveita as páginas livres:
UPDATE manutencao_demo SET atualizado_em = now() WHERE id <= 100000;
SELECT pg_size_pretty(pg_total_relation_size('manutencao_demo')) total,
       pg_size_pretty(pg_relation_size('manutencao_demo')) heap;
-- total 54 MB | heap 45 MB   <- heap não cresceu
VACUUM manutencao_demo;
```

## Cena 4 — DELETE, VACUUM e o VACUUM FULL
Apagar metade da tabela e rodar VACUUM comum: tuplas mortas somem,
mas o arquivo continua com 54 MB — metade é espaço livre interno.
`VACUUM FULL` reescreve a tabela inteira e devolve o espaço ao sistema
(54 MB → 17 MB), porém pega lock exclusivo o tempo todo: ninguém lê
nem escreve. É ferramenta de janela de manutenção, não de rotina. Se
a tabela vai voltar a crescer, o espaço reciclado do VACUUM comum é
exatamente o que você quer.

```sql
DELETE FROM manutencao_demo WHERE id > 100000;
-- DELETE 100000

VACUUM (VERBOSE) manutencao_demo;
-- tuples: 100000 removed, 111756 remain

SELECT pg_size_pretty(pg_total_relation_size('manutencao_demo')) total;
-- 54 MB   <- metade é espaço livre esperando reuso

VACUUM FULL manutencao_demo;   -- lock exclusivo: janela de manutenção

SELECT count(*),
       pg_size_pretty(pg_total_relation_size('manutencao_demo')) total,
       pg_size_pretty(pg_relation_size('manutencao_demo')) heap
FROM manutencao_demo;
-- 100000 | 17 MB | 14 MB
```

## Cena 5 — Autovacuum: quem limpa sozinho
Você não precisa rodar VACUUM na mão: o autovacuum acorda a cada
`autovacuum_naptime` (60s) e limpa a tabela quando as tuplas mortas
passam de `threshold + scale_factor × linhas`. Com os padrões
(50 + 0,2), `pedidos_historico` só dispara com ~200 mil mortas — para
tabela grande e muito atualizada, isso é tarde; ajuste por tabela com
`ALTER TABLE ... SET (autovacuum_vacuum_scale_factor = ...)`. O mesmo
mecanismo roda ANALYZE quando 10% da tabela muda. Desligar o
autovacuum "para ganhar performance" é o erro clássico: o banco incha
até a query morrer.

```sql
SHOW autovacuum;   -- on

SELECT name, setting, unit FROM pg_settings
WHERE name IN ('autovacuum_vacuum_scale_factor',
               'autovacuum_vacuum_threshold',
               'autovacuum_analyze_scale_factor',
               'autovacuum_naptime');
-- autovacuum_analyze_scale_factor | 0.1  |
-- autovacuum_naptime              | 60   | s
-- autovacuum_vacuum_scale_factor  | 0.2  |
-- autovacuum_vacuum_threshold     | 50   |

SELECT relname, reltuples::bigint linhas,
       50 + 0.2 * reltuples AS mortos_pra_disparar
FROM pg_class
WHERE relname IN ('pedidos_historico', 'manutencao_demo');
-- manutencao_demo   |  100000 |  20050
-- pedidos_historico | 1000000 | 200050

-- tabela quente merece limiar menor, sem mexer no servidor inteiro:
ALTER TABLE manutencao_demo SET (
  autovacuum_vacuum_scale_factor = 0.05,
  autovacuum_vacuum_threshold = 100);
SELECT reloptions FROM pg_class WHERE relname = 'manutencao_demo';
-- {autovacuum_vacuum_scale_factor=0.05,autovacuum_vacuum_threshold=100}

ALTER TABLE manutencao_demo RESET (
  autovacuum_vacuum_scale_factor, autovacuum_vacuum_threshold);
```

## Cena 6 — Transação longa segura o VACUUM
Tupla morta só pode sair quando nenhuma transação aberta ainda pode
enxergá-la. Uma transação longa (relatório esquecido, `BEGIN` sem
`COMMIT` na aplicação) congela o horizonte: o VACUUM roda, mas
relata `10000 are dead but not yet removable` e não limpa nada.
Diagnóstico em `pg_stat_activity`: procure `backend_xmin` antigo e
`xact_start` velho. Fechou a transação, o próximo VACUUM limpa tudo
(`n_dead_tup` de 10000 para 0).

```sql
-- terminal 1: transação aberta segurando snapshot
BEGIN;
SELECT count(*) FROM manutencao_demo;
-- (não commita ainda)

-- terminal 2:
UPDATE manutencao_demo SET atualizado_em = now() WHERE id <= 10000;

SELECT pid, state, backend_xmin, now() - xact_start AS duracao,
       left(query, 60) AS query
FROM pg_stat_activity
WHERE datname = 'loja' AND backend_xmin IS NOT NULL;
-- 134 | active | 793 | 00:00:03.157471 | BEGIN; SELECT count(*) ...

VACUUM (VERBOSE) manutencao_demo;
-- tuples: 0 removed, 110149 remain,
--         10000 are dead but not yet removable
-- removable cutoff: 793

SELECT n_dead_tup FROM pg_stat_user_tables
WHERE relname = 'manutencao_demo';
-- 10000   <- VACUUM rodou e não pôde limpar

-- terminal 1: COMMIT;  depois, no terminal 2:
VACUUM manutencao_demo;
SELECT n_dead_tup FROM pg_stat_user_tables
WHERE relname = 'manutencao_demo';
-- 0
```

## Cena 7 — Índice também incha: REINDEX
Cada UPDATE gera entrada nova nos índices; o VACUUM limpa as mortas,
mas páginas de índice meio vazias ficam. Aqui, dois UPDATEs em 50 mil
linhas quase dobraram o índice de status (696 kB → 1328 kB) mesmo
após VACUUM. `REINDEX INDEX CONCURRENTLY` reconstrói sem travar
escrita e volta aos 696 kB. Índice gigante sem uso é outro sintoma:
cruze tamanho com `idx_scan` (ep. 9) antes de reindexar o que talvez
devesse ser apagado.

```sql
SELECT pg_size_pretty(pg_relation_size('idx_manut_status')) antes;
-- 696 kB

UPDATE manutencao_demo SET status = 'enviado' WHERE id <= 50000;
UPDATE manutencao_demo SET status = 'pago'    WHERE id <= 50000;
VACUUM manutencao_demo;

SELECT pg_size_pretty(pg_relation_size('idx_manut_status')) depois;
-- 1328 kB   <- quase o dobro, com as mesmas 100 mil linhas

REINDEX INDEX CONCURRENTLY idx_manut_status;

SELECT pg_size_pretty(pg_relation_size('idx_manut_status')) reindex;
-- 696 kB
```

## Cena 8 — Freeze e wraparound: o relógio dos XIDs
Cada transação consome um XID de 32 bits; sem congelar linhas antigas,
o contador dá a volta (wraparound) e o banco para para se proteger. O
VACUUM congela tuplas velhas (`vacuum_freeze_min_age` 50 milhões) e o
autovacuum força um vacuum anti-wraparound aos 200 milhões
(`autovacuum_freeze_max_age`), mesmo com autovacuum desligado na
tabela. Monitore com `age(datfrozenxid)`: aqui está em 131, ou seja,
banco novo; em produção, idade crescendo sem parar é alarme.

```sql
SELECT name, setting FROM pg_settings
WHERE name IN ('autovacuum_freeze_max_age', 'vacuum_freeze_min_age');
-- autovacuum_freeze_max_age | 200000000
-- vacuum_freeze_min_age     | 50000000

SELECT datname, age(datfrozenxid) AS idade_xid
FROM pg_database WHERE datname = 'loja';
-- loja | 131

SELECT relname, age(relfrozenxid) AS idade
FROM pg_class
WHERE relname IN ('pedidos_historico', 'produtos', 'manutencao_demo');
-- produtos          | 122
-- manutencao_demo   |   3
-- pedidos_historico |  21
```

## Cena 9 — Painel de manutenção e limpeza final
Rotina de quem cuida do banco: olhar `pg_stat_user_tables` (mortas,
último autovacuum), tamanho das tabelas e rodar `VACUUM (ANALYZE)`
manual depois de carga ou limpeza grande. Repare no painel real da
loja: `pedidos_historico` acumulou 200 mil tuplas mortas do INSERT
com ROLLBACK do episódio 9 — abaixo do limiar de 200.050, por isso o
autovacuum ainda não tinha limpado. VACUUM ANALYZE manual resolveu e
a tabela caiu de 244 MB para 225 MB. A tabela de demonstração é
removida: estado final limpo para o próximo módulo.

```sql
SELECT relname, n_live_tup, n_dead_tup, last_autovacuum,
       autovacuum_count
FROM pg_stat_user_tables
ORDER BY n_dead_tup DESC LIMIT 5;
-- pedidos_historico | 1000000 | 200000 | 2026-12-23 12:22:08 | 1
-- produtos          |       7 |     35 |                     | 0
-- pedidos           |       9 |      6 |                     | 0

SELECT relname, pg_size_pretty(pg_total_relation_size(relid)) tamanho
FROM pg_stat_user_tables
ORDER BY pg_total_relation_size(relid) DESC LIMIT 5;
-- pedidos_historico  | 244 MB
-- manutencao_demo    |  33 MB
-- clientes_historico | 4072 kB

DROP TABLE manutencao_demo;
VACUUM (ANALYZE) pedidos_historico;
VACUUM (ANALYZE) clientes_historico;

SELECT (SELECT count(*) FROM pedidos_historico) historico,
       (SELECT count(*) FROM clientes_historico) clientes_hist,
       (SELECT count(*) FROM produtos) produtos;
-- 1000000 | 50000 | 7

SELECT relname, n_live_tup, n_dead_tup,
       pg_size_pretty(pg_total_relation_size(relid)) tamanho
FROM pg_stat_user_tables
WHERE relname IN ('pedidos_historico', 'clientes_historico');
-- pedidos_historico  | 1000000 | 0 | 225 MB
-- clientes_historico |   50000 | 0 | 4064 kB
```

## Cena 10 — Exercício e ponte
- Exercício: recrie uma tabela de demonstração com 100 mil linhas,
  atualize 30 mil e, sem rodar VACUUM manual, descubra em quanto
  tempo o autovacuum limpa sozinho (acompanhe `n_dead_tup` e
  `last_autovacuum` em `pg_stat_user_tables`). Depois repita com
  `autovacuum_vacuum_scale_factor = 0.05` na tabela e compare.
- Ponte: "Fecha o Módulo 3: índice certo, plano lido e banco limpo.
  No Episódio 12 começa o Módulo 4, os recursos que só o Postgres
  tem: JSONB, documento dentro do relacional."

## Prompt de foco (NotebookLM)
Mostre o SQL e as saídas completas na tela em pelo menos 70% dos
slides: a revisão do índice de UF (118 ms para 42 ms, Seq Scan com
40 mil linhas removidas virando Bitmap Index Scan), a tabela de
200 mil linhas inchando de 36 MB para 53 MB com 100 mil tuplas mortas
e Heap Fetches: 1828, o VACUUM (VERBOSE) removendo 100 mil tuplas sem
encolher o arquivo e derrubando os buffers de 3720 para 82 com Heap
Fetches: 0, DELETE de metade da tabela com VACUUM comum mantendo
54 MB contra VACUUM FULL caindo para 17 MB com lock exclusivo, o
limiar do autovacuum (50 + 0,2 × linhas = 200.050 mortas no
histórico) e o ajuste por tabela, a transação longa segurando o
VACUUM com "10000 are dead but not yet removable" e o diagnóstico em
pg_stat_activity, o índice inchando de 696 kB para 1328 kB e o REINDEX
CONCURRENTLY voltando a 696 kB, age(datfrozenxid) e o freeze
anti-wraparound, e o painel final com as 200 mil mortas escondidas do
episódio 9 limpas no VACUUM ANALYZE (244 MB para 225 MB). Formato
Explicativo, estilo Clássico, revisar notas ligado.
