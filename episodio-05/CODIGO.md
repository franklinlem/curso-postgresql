# Código — Episódio 5: Subqueries, CTEs e window functions

Testado no frank-note (PostgreSQL 19.0, banco `loja` no estado final do episódio 4:
7 produtos, clientes Ana/Bruno/Carla, só o pedido da Ana com itens, total 609.70).
A Cena 2 semeia as vendas de dezembro e a coluna `categoria` — rode uma única vez;
o estado final (4 pedidos pagos/enviados com itens, receita 3760.22) é a base do episódio 6.

## Cena 1 — Revisão do exercício do episódio 4
Produtos sem venda com LEFT JOIN + IS NULL, e o cliente de maior ticket médio
(primeiro o total por pedido, depois a média — subconsulta virando CTE).

```sql
SELECT pr.nome FROM produtos pr
LEFT JOIN itens_pedido i ON i.produto_id = pr.id
WHERE i.produto_id IS NULL
ORDER BY pr.nome;
-- Cadeira ergonômica | Headset gamer | Monitor 27 pol | Teclado ABNT2 | Webcam HD (5)

WITH total_pedido AS (
  SELECT p.cliente_id, sum(i.quantidade * i.preco_unitario) AS total
  FROM pedidos p
  JOIN itens_pedido i ON i.pedido_id = p.id
  WHERE p.status <> 'cancelado'
  GROUP BY p.id, p.cliente_id
)
SELECT c.nome, round(avg(t.total), 2) AS ticket_medio
FROM total_pedido t
JOIN clientes c ON c.id = t.cliente_id
GROUP BY c.nome
ORDER BY ticket_medio DESC
LIMIT 1;
-- Ana Souza | 609.70
```

## Cena 2 — Semeando dezembro (CTE com INSERT ... RETURNING)
CTE não é só leitura: dá para inserir o pedido e os itens numa tacada, usando o
id retornado. E a loja ganha `categoria` para o PARTITION BY da Cena 5.

```sql
ALTER TABLE produtos ADD COLUMN categoria text;

UPDATE produtos SET categoria = CASE
  WHEN nome = 'Monitor 27 pol' THEN 'vídeo'
  WHEN nome = 'Cadeira ergonômica' THEN 'móveis'
  ELSE 'periféricos'
END;
-- UPDATE 7

WITH novo AS (
  INSERT INTO pedidos (cliente_id, status, criado_em)
  VALUES (2, 'pago', '2026-12-05 10:00-03')
  RETURNING id
)
INSERT INTO itens_pedido (pedido_id, produto_id, quantidade, preco_unitario)
SELECT id, 5, 1, 459.90 FROM novo          -- Headset gamer
UNION ALL
SELECT id, 6, 1, 249.90 FROM novo;         -- Webcam HD
-- INSERT 0 2  (Bruno: 709.80)

WITH novo AS (
  INSERT INTO pedidos (cliente_id, status, criado_em)
  VALUES (3, 'pago', '2026-12-12 10:00-03')
  RETURNING id
)
INSERT INTO itens_pedido (pedido_id, produto_id, quantidade, preco_unitario)
SELECT id, 3, 1, 1199.00 FROM novo         -- Monitor 27 pol
UNION ALL
SELECT id, 4, 1, 899.90 FROM novo;         -- Cadeira ergonômica
-- INSERT 0 2  (Carla: 2098.90)

WITH novo AS (
  INSERT INTO pedidos (cliente_id, status, criado_em)
  VALUES (1, 'pago', '2026-12-21 10:00-03')
  RETURNING id
)
INSERT INTO itens_pedido (pedido_id, produto_id, quantidade, preco_unitario)
SELECT id, 7, 2, 170.91 FROM novo;         -- 2x Teclado ABNT2
-- INSERT 0 1  (Ana, segundo pedido: 341.82)
```

## Cena 3 — CTE: nomear a subconsulta e ler de cima para baixo
`WITH nome AS (...)` dá nome ao resultado intermediário. A consulta principal
filtra e ordena sobre ele — e CTEs encadeiam: a segunda usa a primeira.

```sql
WITH total_por_cliente AS (
  SELECT c.nome, sum(i.quantidade * i.preco_unitario) AS total
  FROM clientes c
  JOIN pedidos p ON p.cliente_id = c.id
  JOIN itens_pedido i ON i.pedido_id = p.id
  WHERE p.status IN ('pago', 'enviado')
  GROUP BY c.nome
)
SELECT nome, total
FROM total_por_cliente
WHERE total > 900
ORDER BY total DESC;
-- Carla Mendes | 2098.90
-- Ana Souza    |  951.52

WITH total_pedido AS (
  SELECT p.id, sum(i.quantidade * i.preco_unitario) AS total
  FROM pedidos p
  JOIN itens_pedido i ON i.pedido_id = p.id
  WHERE p.status IN ('pago', 'enviado')
  GROUP BY p.id
),
resumo AS (
  SELECT count(*) AS pedidos, sum(total) AS receita, avg(total) AS ticket_medio
  FROM total_pedido
)
SELECT pedidos, receita, round(ticket_medio, 2) AS ticket_medio
FROM resumo;
-- 4 | 3760.22 | 940.06
```

## Cena 4 — Window functions: agregar sem colapsar as linhas
GROUP BY resume e some com o detalhe. `OVER ()` calcula sobre a janela inteira
e mantém cada linha: ranking e participação na receita lado a lado.

```sql
WITH receita AS (
  SELECT pr.nome, sum(i.quantidade * i.preco_unitario) AS total
  FROM produtos pr
  JOIN itens_pedido i ON i.produto_id = pr.id
  GROUP BY pr.nome
)
SELECT nome, total,
       row_number() OVER (ORDER BY total DESC) AS posicao,
       rank()       OVER (ORDER BY total DESC) AS ranking,
       round(100 * total / sum(total) OVER (), 1) AS pct_receita
FROM receita
ORDER BY total DESC;
-- Monitor 27 pol     | 1199.00 | 1 | 1 | 31.9
-- Cadeira ergonômica |  899.90 | 2 | 2 | 23.9
-- Headset gamer      |  459.90 | 3 | 3 | 12.2
-- Teclado mecânico   |  349.90 | 4 | 4 |  9.3
-- Teclado ABNT2      |  341.82 | 5 | 5 |  9.1
-- Mouse sem fio      |  259.80 | 6 | 6 |  6.9
-- Webcam HD          |  249.90 | 7 | 7 |  6.6
```
`row_number` nunca empata; `rank` empata e pula o próximo número (1, 1, 3).
`sum(total) OVER ()` é o total geral repetido em cada linha — é ele que vira o %.

## Cena 5 — PARTITION BY: uma janela por grupo
`PARTITION BY categoria` reinicia a numeração em cada categoria. Para ficar só
com o top 1, a window vai numa CTE e o filtro, fora dela.

```sql
SELECT categoria, nome, preco,
       row_number() OVER (PARTITION BY categoria ORDER BY preco DESC) AS pos_na_categoria
FROM produtos
ORDER BY categoria, pos_na_categoria;
-- móveis      | Cadeira ergonômica | 899.90 | 1
-- periféricos | Headset gamer      | 459.90 | 1
-- periféricos | Teclado mecânico   | 349.90 | 2
-- periféricos | Webcam HD          | 249.90 | 3
-- periféricos | Teclado ABNT2      | 170.91 | 4
-- periféricos | Mouse sem fio      | 129.90 | 5
-- vídeo       | Monitor 27 pol     | 1199.00 | 1

WITH ranking AS (
  SELECT categoria, nome, preco,
         row_number() OVER (PARTITION BY categoria ORDER BY preco DESC) AS rn
  FROM produtos
)
SELECT categoria, nome, preco
FROM ranking
WHERE rn = 1
ORDER BY categoria;
-- móveis | Cadeira ergonômica | 899.90
-- periféricos | Headset gamer | 459.90
-- vídeo | Monitor 27 pol | 1199.00
```

## Cena 6 — Total acumulado: ORDER BY dentro do OVER
Com ORDER BY na janela, o `sum` vira acumulado linha a linha, na ordem das datas.

```sql
WITH total_pedido AS (
  SELECT p.id, p.criado_em::date AS data, c.nome AS cliente,
         sum(i.quantidade * i.preco_unitario) AS total
  FROM pedidos p
  JOIN clientes c ON c.id = p.cliente_id
  JOIN itens_pedido i ON i.pedido_id = p.id
  WHERE p.status IN ('pago', 'enviado')
  GROUP BY p.id, p.criado_em, c.nome
)
SELECT data, cliente, total,
       sum(total) OVER (ORDER BY data, id) AS acumulado
FROM total_pedido
ORDER BY data, id;
-- 2026-12-05 | Bruno Lima   |  709.80 |  709.80
-- 2026-12-12 | Carla Mendes | 2098.90 | 2808.70
-- 2026-12-20 | Ana Souza    |  609.70 | 3418.40
-- 2026-12-21 | Ana Souza    |  341.82 | 3760.22
```

## Cena 7 — LAG: comparar com a linha anterior
`lag(total)` traz o valor da linha anterior da janela; com PARTITION BY cliente,
a comparação é com o pedido anterior do mesmo cliente. `lead` é o espelho
(próxima linha). Primeira linha de cada janela: NULL.

```sql
WITH total_pedido AS (
  SELECT p.id, p.criado_em::date AS data, c.nome AS cliente,
         sum(i.quantidade * i.preco_unitario) AS total
  FROM pedidos p
  JOIN clientes c ON c.id = p.cliente_id
  JOIN itens_pedido i ON i.pedido_id = p.id
  WHERE p.status IN ('pago', 'enviado')
  GROUP BY p.id, p.criado_em, c.nome
)
SELECT cliente, data, total,
       lag(total) OVER (PARTITION BY cliente ORDER BY data, id) AS pedido_anterior,
       total - lag(total) OVER (PARTITION BY cliente ORDER BY data, id) AS diferenca
FROM total_pedido
ORDER BY cliente, data, id;
-- Ana Souza    | 2026-12-20 | 609.70 | (NULL) | (NULL)
-- Ana Souza    | 2026-12-21 | 341.82 | 609.70 | -267.88
-- Bruno Lima   | 2026-12-05 | 709.80 | (NULL) | (NULL)
-- Carla Mendes | 2026-12-12 | 2098.90 | (NULL) | (NULL)
```

## Cena 8 — Erros comuns (erro real do teste)
Filtrar a window no WHERE da mesma consulta não funciona: window é calculada
depois do WHERE. O conserto é a CTE da Cena 5.

```sql
SELECT nome, row_number() OVER (ORDER BY preco DESC) AS rn
FROM produtos
WHERE rn = 1;
-- ERROR: column "rn" does not exist
```
Outros dois: esquecer o PARTITION BY e ranquear a loja inteira achando que é
por categoria; e confundir o ORDER BY de dentro do OVER (ordem da janela) com
o ORDER BY final (ordem de exibição) — são independentes.

## Cena 9 — Exercício e ponte
- Exercício: ranking de clientes por total gasto com `rank()` e o % de cada um
  na receita; e o produto mais barato de cada categoria (top 1 com ORDER BY preco).
- Ponte: "Ranking, acumulado e comparação com a linha anterior sem subconsulta
  aninhada. No Episódio 6, funções de data e texto: o relatório mensal de vendas
  com date_trunc, string_agg e FILTER."

## Prompt de foco (NotebookLM)
Mostre o SQL completo na tela em pelo menos 70% dos slides: a revisão do
exercício, a CTE com INSERT ... RETURNING semeando dezembro, total por cliente
com WITH, ranking de produtos com row_number/rank e % da receita, PARTITION BY
categoria com top 1, total acumulado por data, LAG por cliente e o erro real de
filtrar window no WHERE. Use os números reais da loja (receita 3760.22, Carla
2098.90, monitor 31,9% da receita). Formato Explicativo, estilo Clássico,
revisar notas ligado.
