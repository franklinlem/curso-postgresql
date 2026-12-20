# Código — Episódio 3: CRUD e consultas na loja

Testado no frank-note (PostgreSQL 19.0, banco `loja`, estado pós-episódio 2:
3 produtos, clientes Ana e Bruno, pedido 1 da Ana com itens).

## Cena 1 — INSERT com RETURNING: inserir e já ver o que entrou
```sql
INSERT INTO produtos (nome, preco, estoque) VALUES
  ('Cadeira ergonômica', 899.90, 8),
  ('Headset gamer',      459.90, 15),
  ('Webcam HD',          249.90, 20),
  ('Teclado ABNT2',      189.90, 25)
RETURNING id, nome, preco;
-- ids 4 a 7

INSERT INTO clientes (nome, email)
VALUES ('Carla Mendes', 'carla@exemplo.com')
RETURNING id, nome;

INSERT INTO pedidos (cliente_id, status) VALUES
  (2, 'pendente'), (3, 'pago'), (3, 'cancelado')
RETURNING id, cliente_id, status;
```
- `RETURNING` devolve a linha inserida, com o id gerado — sem precisar de um
  segundo SELECT para descobrir o que o banco criou.

## Cena 2 — SELECT com WHERE: filtrar de verdade
```sql
SELECT nome, preco, estoque FROM produtos
WHERE preco >= 200 AND estoque > 10
ORDER BY preco DESC;
-- Headset gamer 459.90 | Teclado mecânico 349.90 | Webcam HD 249.90 (3 linhas)

SELECT nome, preco FROM produtos
WHERE preco BETWEEN 100 AND 500
ORDER BY preco;
-- 5 produtos

SELECT * FROM pedidos WHERE status IN ('pago', 'enviado');
-- 2 pedidos
```
- `AND`/`OR`, `BETWEEN` (inclusivo nas duas pontas) e `IN` cobrem 90% dos
  filtros do dia a dia.

## Cena 3 — ORDER BY, LIMIT e OFFSET: paginação
```sql
SELECT nome, preco FROM produtos ORDER BY preco DESC LIMIT 3;
-- Monitor 27 pol | Cadeira ergonômica | Headset gamer

SELECT nome, preco FROM produtos ORDER BY preco DESC LIMIT 3 OFFSET 3;
-- Teclado mecânico | Webcam HD | Teclado ABNT2

SELECT nome, preco FROM produtos ORDER BY preco DESC LIMIT 3 OFFSET 6;
-- Mouse sem fio
```
- Sem `ORDER BY`, o banco não garante ordem nenhuma — paginar sem ordenar é
  repetir e pular itens entre páginas.

## Cena 4 — DISTINCT e busca por texto: LIKE x ILIKE
```sql
SELECT DISTINCT status FROM pedidos;
-- cancelado | pago | pendente

SELECT nome FROM produtos WHERE nome LIKE 'Teclado%';
-- Teclado mecânico | Teclado ABNT2

SELECT nome FROM produtos WHERE nome LIKE '%teclado%';
-- 0 linhas: LIKE diferencia maiúsculas

SELECT nome FROM produtos WHERE nome ILIKE '%teclado%';
-- Teclado mecânico | Teclado ABNT2
```
- `%` é o curinga "qualquer coisa"; `ILIKE` é o `LIKE` sem diferenciar
  maiúsculas — o que você quer numa busca de usuário.

## Cena 5 — UPDATE com RETURNING (e sempre com WHERE)
```sql
UPDATE produtos SET estoque = estoque - 2
WHERE id = 2
RETURNING nome, estoque;
-- Mouse sem fio | 28 (era 30)

UPDATE pedidos SET status = 'enviado'
WHERE id = 1
RETURNING id, status;

UPDATE produtos SET preco = round(preco * 0.9, 2)
WHERE nome = 'Teclado ABNT2'
RETURNING nome, preco;
-- Teclado ABNT2 | 170.91 (10% off sobre 189.90)
```

## Cena 6 — O UPDATE sem WHERE, em ambiente controlado
```sql
BEGIN;
UPDATE produtos SET estoque = 0;
-- UPDATE 7  ← a tabela inteira!
ROLLBACK;

SELECT count(*) FROM produtos WHERE estoque = 0;
-- 0: o ROLLBACK desfez tudo
```
- Sem `WHERE`, o UPDATE atinge todas as linhas. A transação aqui é a rede de
  segurança — transações a fundo são o episódio 8.

## Cena 7 — DELETE com RETURNING
```sql
DELETE FROM pedidos WHERE status = 'cancelado'
RETURNING id, cliente_id, status;
-- o pedido cancelado da Carla, apagado e confirmado na tela

INSERT INTO produtos (nome, preco, estoque)
VALUES ('Produto temporário', 1.00, 1) RETURNING id;
DELETE FROM produtos WHERE nome = 'Produto temporário' RETURNING id, nome;
```
- Estado final da loja: 7 produtos, 3 clientes, pedidos: Ana = enviado,
  Bruno = pendente, Carla = pago.

## Cena 8 — Exercício e ponte
- Exercício: listar os produtos com estoque abaixo de 10 ordenados por preço,
  dar 5% de desconto num produto com UPDATE ... RETURNING e buscar produtos
  com ILIKE usando um termo em minúsculas.
- Ponte: "CRUD dominado numa tabela só. No Episódio 4, JOINs e agregações:
  relatório de vendas por cliente e por produto, juntando as quatro tabelas."

## Prompt de foco (NotebookLM)
Mostre o SQL completo na tela em pelo menos 70% dos slides: INSERT com
RETURNING, WHERE com AND/BETWEEN/IN, paginação com LIMIT/OFFSET nas três
páginas, DISTINCT, LIKE x ILIKE com o resultado de 0 linhas, UPDATE com
RETURNING, o UPDATE sem WHERE com ROLLBACK e DELETE com RETURNING. Formato
Explicativo, estilo Clássico, revisar notas ligado.
