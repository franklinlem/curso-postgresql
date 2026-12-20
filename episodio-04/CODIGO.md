# Código — Episódio 4: JOINs e agregações

Testado no frank-note (PostgreSQL 19.0, banco `loja` no estado final do episódio 3: 7 produtos, clientes Ana/Bruno/Carla, pedido da Ana enviado totalizando 609.70).

## Cena 1 — INNER JOIN x LEFT JOIN
INNER só traz quem tem correspondência dos dois lados; LEFT traz todos da esquerda, com NULL onde não há par. É a diferença entre "clientes que compraram" e "todos os clientes, compraram ou não".

```sql
SELECT c.nome, count(p.id) AS pedidos
FROM clientes c
LEFT JOIN pedidos p ON p.cliente_id = c.id
GROUP BY c.nome
ORDER BY pedidos DESC, c.nome;
-- Ana Souza 1 | Bruno Lima 1 | Carla Mendes 1
```
Armadilha: `count(*)` com LEFT JOIN conta a linha de NULL como 1 — conte a coluna da direita: `count(p.id)`.

## Cena 2 — Quanto cada cliente gastou
```sql
SELECT c.nome, sum(i.quantidade * i.preco_unitario) AS total_gasto
FROM clientes c
JOIN pedidos p ON p.cliente_id = c.id
JOIN itens_pedido i ON i.pedido_id = p.id
WHERE p.status <> 'cancelado'
GROUP BY c.nome
ORDER BY total_gasto DESC;
-- Ana Souza | 609.70
```

## Cena 3 — Receita por produto (inclusive os que nunca venderam)
```sql
SELECT pr.nome, sum(i.quantidade) AS unidades,
       sum(i.quantidade * i.preco_unitario) AS receita
FROM produtos pr
LEFT JOIN itens_pedido i ON i.produto_id = pr.id
GROUP BY pr.nome
ORDER BY receita DESC NULLS LAST;
-- Teclado mecânico 1 | 349.90
-- Mouse sem fio    2 | 259.80
-- (5 produtos com NULL: nunca venderam)
```
`NULLS LAST`: sem isso, NULL aparece no topo do DESC e o "mais vendido" vira um produto sem venda.

## Cena 4 — Ticket médio por status (subconsulta)
```sql
SELECT status, count(*) AS qtd, avg(total) AS ticket_medio
FROM (
  SELECT p.status, sum(i.quantidade * i.preco_unitario) AS total
  FROM pedidos p
  JOIN itens_pedido i ON i.pedido_id = p.id
  GROUP BY p.id, p.status
) t
GROUP BY status
ORDER BY status;
-- enviado | 1 | 609.70
```
Primeiro total por pedido, depois a média dos totais — média direta dos itens daria outro número.

## Cena 5 — HAVING: filtrar depois de agrupar
```sql
SELECT c.nome, sum(i.quantidade * i.preco_unitario) AS total
FROM clientes c
JOIN pedidos p ON p.cliente_id = c.id
JOIN itens_pedido i ON i.pedido_id = p.id
GROUP BY c.nome
HAVING sum(i.quantidade * i.preco_unitario) > 500
ORDER BY total DESC;
-- Ana Souza | 609.70
```
WHERE filtra linhas antes do GROUP BY; HAVING filtra grupos depois. Trocar um pelo outro é o erro clássico.

## Cena 6 — Quem nunca comprou / o que nunca vendeu
```sql
SELECT nome FROM clientes
WHERE id NOT IN (SELECT cliente_id FROM pedidos);
-- (0 rows) — todos já têm pedido

SELECT count(*) AS produtos_sem_venda FROM produtos pr
WHERE NOT EXISTS (SELECT 1 FROM itens_pedido i WHERE i.produto_id = pr.id);
-- 5
```
Prefira `NOT EXISTS`: se a subconsulta do `NOT IN` tiver um NULL, o resultado inteiro vira vazio sem erro nenhum.

## Cena 7 — Exercício e ponte
- Exercício: listar os produtos sem venda pelo nome (LEFT JOIN + IS NULL) e o cliente com maior ticket médio.
- Ponte: "Consultas de relatório prontas. No Episódio 5, CTEs e window functions: ranking de produtos e total acumulado sem subconsulta aninhada."

## Prompt de foco (NotebookLM)
Mostre o SQL completo na tela em pelo menos 70% dos slides: os JOINs com as tabelas ligadas visualmente, GROUP BY com sum/count/avg, HAVING x WHERE, LEFT JOIN com NULL e a armadilha do count(*). Use os resultados reais da loja (Ana 609.70, 5 produtos sem venda). Formato Explicativo, estilo Clássico, revisar notas ligado.
