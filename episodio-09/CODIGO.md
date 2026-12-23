# Código — Episódio 9: Índices: B-tree e além

Testado no frank-note (PostgreSQL 19.0, banco `loja` no estado final do
episódio 8). Abre o módulo 3, Performance. Para o índice fazer diferença
visível, criamos uma tabela separada de demonstração,
`pedidos_historico`, com 1 milhão de linhas — a loja dos episódios
anteriores não é alterada. Estado final: função `baixar_estoque`,
`pedidos_historico` (1 milhão de linhas, 143 MB com índices) com índices
`idx_hist_cliente`, `idx_hist_cliente_status_data`, `idx_hist_pendentes`
(parcial), `idx_hist_status_lower` (expressão) e `idx_hist_tags_gin`
(GIN), e `idx_produtos_nome_lower` em `produtos` — base do episódio 10
(EXPLAIN ANALYZE). Tempos variam por máquina; os abaixo são os reais
desta gravação de teste.

## Cena 1 — Revisão do exercício do episódio 8
Função `baixar_estoque` com FOR UPDATE: trava a linha, valida e dá baixa.
Testada dentro de transação com ROLLBACK para não alterar a loja.

```sql
CREATE OR REPLACE FUNCTION baixar_estoque(p_produto_id bigint, p_quantidade int)
RETURNS int LANGUAGE plpgsql AS $$
DECLARE v_estoque int;
BEGIN
  IF p_quantidade <= 0 THEN RAISE EXCEPTION 'quantidade invalida: %', p_quantidade; END IF;
  SELECT estoque INTO v_estoque FROM produtos WHERE id = p_produto_id FOR UPDATE;
  IF NOT FOUND THEN RAISE EXCEPTION 'produto % nao existe', p_produto_id; END IF;
  IF v_estoque < p_quantidade THEN RAISE EXCEPTION 'estoque insuficiente: %', v_estoque; END IF;
  UPDATE produtos SET estoque = estoque - p_quantidade WHERE id = p_produto_id
  RETURNING estoque INTO v_estoque;
  RETURN v_estoque;
END; $$;

BEGIN;
SELECT baixar_estoque(3, 2);   -- 3 (monitor 5 -> 3)
SELECT baixar_estoque(3, 99);
-- ERROR: estoque insuficiente: 3
ROLLBACK;
SELECT estoque FROM produtos WHERE id = 3;  -- continua 5
```

## Cena 2 — Um milhão de pedidos: o problema
Índice em tabela de 9 linhas não mostra nada. Geramos o histórico que a
loja teria depois de anos de operação, com `generate_series` e
`random()` com semente fixa para reproduzir os mesmos números.

```sql
SELECT setseed(0.42);
CREATE TABLE pedidos_historico AS
SELECT g AS id,
       1 + (random()*49999)::int AS cliente_id,
       CASE WHEN random() < 0.02 THEN 'pendente'
            WHEN random() < 0.55 THEN 'pago'
            WHEN random() < 0.97 THEN 'enviado'
            ELSE 'cancelado' END AS status,
       now() - (random() * interval '3 years') AS criado_em,
       round((random()*2000)::numeric, 2) AS total
FROM generate_series(1, 1000000) g;
-- SELECT 1000000 (7,3 s nesta máquina)

SELECT status, count(*) FROM pedidos_historico GROUP BY 1 ORDER BY 2 DESC;
-- pago      | 539447
-- enviado   | 427588
-- pendente  |  19984   (2%: a fila que importa)
-- cancelado |  12981
```

## Cena 3 — Sem índice: Seq Scan varre tudo
Buscar os pedidos de um cliente sem índice obriga o PostgreSQL a ler a
tabela inteira: 1 milhão de linhas examinadas para achar 13.

```sql
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT * FROM pedidos_historico WHERE cliente_id = 12345;
-- Gather (actual time=8.835..49.592 rows=13 loops=1)
--   Workers Planned: 2
--   Buffers: shared hit=7424
--   -> Parallel Seq Scan on pedidos_historico (rows=4.33 loops=3)
--        Filter: (cliente_id = 12345)
--        Rows Removed by Filter: 333329
-- Execution Time: 49.658 ms
```

## Cena 4 — B-tree: o índice padrão
`CREATE INDEX` sem tipo cria B-tree: árvore ordenada, busca em poucos
saltos. Mesma consulta: de 49,7 ms e 7.424 buffers para 0,12 ms e 16
buffers. O índice ocupa 7.800 kB — espaço em troca de velocidade.

```sql
CREATE INDEX idx_hist_cliente ON pedidos_historico (cliente_id);
ANALYZE pedidos_historico;

EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT * FROM pedidos_historico WHERE cliente_id = 12345;
-- Bitmap Heap Scan (actual time=0.083..0.098 rows=13 loops=1)
--   Recheck Cond: (cliente_id = 12345)
--   Heap Blocks: exact=13
--   Buffers: shared hit=13 read=3
--   -> Bitmap Index Scan on idx_hist_cliente (rows=13)
--        Index Cond: (cliente_id = 12345)
-- Execution Time: 0.120 ms

SELECT pg_size_pretty(pg_relation_size('idx_hist_cliente'));
-- 7800 kB
```

## Cena 5 — Índice composto: ordem das colunas importa
Consulta típica da tela do cliente: pedidos pagos, mais recentes
primeiro. O composto `(cliente_id, status, criado_em DESC)` responde
filtro e ordenação de uma vez — some o Sort do plano. Regra: igualdade
primeiro, ordenação por último; e o índice só serve para buscas que
começam pela primeira coluna (prefixo à esquerda).

```sql
CREATE INDEX idx_hist_cliente_status_data
  ON pedidos_historico (cliente_id, status, criado_em DESC);

EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT * FROM pedidos_historico
WHERE cliente_id = 12345 AND status = 'pago'
ORDER BY criado_em DESC LIMIT 5;
-- Limit (rows=5)
--   -> Index Scan using idx_hist_cliente_status_data (rows=5)
--        Index Cond: ((cliente_id = 12345) AND (status = 'pago'))
-- Execution Time: 0.117 ms   (sem Sort: já vem ordenado do índice)
```

## Cena 6 — Índice parcial: só a fila que importa
A fila de pendentes é 2% da tabela. Índice parcial indexa só essas
linhas: 456 kB contra 7.800 kB do índice completo, e a consulta da fila
cai de 139 ms para 0,11 ms.

```sql
-- antes: Parallel Seq Scan + Sort, Execution Time: 139.483 ms
CREATE INDEX idx_hist_pendentes
  ON pedidos_historico (criado_em) WHERE status = 'pendente';

EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT * FROM pedidos_historico
WHERE status = 'pendente' ORDER BY criado_em LIMIT 10;
-- Limit (rows=10)
--   -> Index Scan using idx_hist_pendentes (rows=10)
-- Execution Time: 0.111 ms

SELECT pg_size_pretty(pg_relation_size('idx_hist_pendentes'));
-- 456 kB
```

## Cena 7 — Índice de expressão
Se a consulta usa `lower(status)`, índice na coluna pura não serve: o
índice precisa ser da expressão. De 328 ms para 18 ms. O mesmo vale
para busca de produto sem diferenciar maiúsculas:
`idx_produtos_nome_lower` em `produtos (lower(nome))` — na tabela
pequena o planejador continua preferindo Seq Scan, e está certo: índice
não é obrigatório, é uma opção que o planejador avalia.

```sql
-- antes: Parallel Seq Scan, Execution Time: 327.819 ms
CREATE INDEX idx_hist_status_lower ON pedidos_historico (lower(status));
ANALYZE pedidos_historico;

EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT count(*) FROM pedidos_historico WHERE lower(status) = 'pendente';
-- Aggregate (rows=1)
--   -> Bitmap Heap Scan (rows=19984)
--        -> Bitmap Index Scan on idx_hist_status_lower
--             Index Cond: (lower(status) = 'pendente')
-- Execution Time: 17.789 ms

CREATE INDEX idx_produtos_nome_lower ON produtos (lower(nome));
EXPLAIN (COSTS OFF) SELECT * FROM produtos WHERE lower(nome) = 'monitor 27 pol';
-- Seq Scan on produtos  (7 linhas: varrer é mais barato que o índice)
```

## Cena 8 — GIN: quando o dado é uma lista
B-tree ordena valores únicos; para "contém esta tag" dentro de um array,
o tipo é GIN, que indexa cada elemento. 1.000 pedidos VIP entre 1
milhão: de 584 ms para 2,2 ms. É o mesmo GIN do JSONB (ep. 12) e do
full-text (ep. 13). GiST, o primo dele, aparece em faixas e geometria.

```sql
ALTER TABLE pedidos_historico ADD COLUMN tags text[];
UPDATE pedidos_historico SET tags =
  CASE WHEN id % 1000 = 0 THEN ARRAY['vip','urgente']
       WHEN id % 10 = 0   THEN ARRAY['promo']
       ELSE ARRAY['normal'] END;

-- antes: Parallel Seq Scan, Execution Time: 584.334 ms
CREATE INDEX idx_hist_tags_gin ON pedidos_historico USING gin (tags);
ANALYZE pedidos_historico;

EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT count(*) FROM pedidos_historico WHERE tags @> ARRAY['vip'];
-- Aggregate (rows=1)
--   -> Bitmap Heap Scan (rows=1000)
--        -> Bitmap Index Scan on idx_hist_tags_gin
--             Index Cond: (tags @> '{vip}')
-- Execution Time: 2.230 ms
```

## Cena 9 — Quando o índice atrapalha
Índice em coluna de baixa seletividade não compensa: `status = 'pago'`
é 54% da tabela, o planejador ignora o índice e varre — mas o índice
continua custando espaço e escrita. `pg_stat_user_indexes` mostra quem
nunca é usado (`idx_scan = 0`): candidato a DROP. Cada índice também é
atualizado a cada INSERT/UPDATE: índice demais deixa a escrita lenta.

```sql
CREATE INDEX idx_hist_status ON pedidos_historico (status);
ANALYZE pedidos_historico;

EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT count(*) FROM pedidos_historico WHERE status = 'pago';
-- Parallel Seq Scan (o índice em status foi ignorado: 54% da tabela)

SELECT indexrelname, idx_scan,
       pg_size_pretty(pg_relation_size(indexrelid)) AS tamanho
FROM pg_stat_user_indexes WHERE relname = 'pedidos_historico'
ORDER BY indexrelname;
-- idx_hist_cliente             | 2 | 7800 kB
-- idx_hist_cliente_status_data | 1 | 39 MB
-- idx_hist_pendentes           | 1 | 456 kB
-- idx_hist_status              | 0 | 6800 kB   <- nunca usado
-- idx_hist_tags_gin            | 1 | 1112 kB

DROP INDEX idx_hist_status;
```

## Cena 10 — Exercício e ponte
- Exercício: crie o índice para a consulta "pedidos de um cliente num
  período" (`cliente_id` + faixa de `criado_em`), meça com
  `EXPLAIN (ANALYZE, BUFFERS)` antes e depois, e confira em
  `pg_stat_user_indexes` se ele é usado.
- Ponte: "Hoje criamos os índices; no Episódio 10 a gente aprende a ler
  o plano inteiro com EXPLAIN ANALYZE — custo, linhas estimadas contra
  reais e como caçar a query lenta ao vivo."

## Prompt de foco (NotebookLM)
Mostre o SQL completo na tela em pelo menos 70% dos slides: a função
baixar_estoque com o erro de estoque insuficiente, a geração de 1 milhão
de linhas com generate_series e a distribuição de status (pago 539447,
pendente 19984), o Parallel Seq Scan de 49,658 ms virando Bitmap Index
Scan de 0,120 ms com o B-tree, o índice composto sem Sort, o parcial de
456 kB derrubando a fila de pendentes de 139 ms para 0,111 ms, o índice
de expressão lower(status) de 328 ms para 18 ms, o GIN de tags de
584 ms para 2,230 ms e o pg_stat_user_indexes mostrando idx_scan = 0 no
índice de status que foi dropado. Formato Explicativo, estilo Clássico,
revisar notas ligado.
