# Código — Episódio 8: Transações, isolamento e locks

Testado no frank-note (PostgreSQL 19.0, banco `loja` no estado final do
episódio 7: receita out 509.70 / nov 2098.90 / dez 3760.22, monitor com
estoque 5). As cenas de concorrência usam dois terminais (A e B) na mesma
base. Estado final: view `pedidos_resumo`, trigger
`trg_impedir_estoque_negativo`, tabela `contas` (Ana 1250.00, Bruno 500.00,
Carla 1750.00, total 3500.00) e função `transferir` — base do episódio 9.
Estoques voltam aos valores do episódio 7 (teclado 12, mouse 28, monitor 5).

## Cena 1 — Revisão do exercício do episódio 7
View `pedidos_resumo` usando `total_pedido` e `string_agg`; trigger que
impede estoque negativo com RAISE EXCEPTION — ela vai ser a rede de
segurança das transações deste episódio.

```sql
CREATE OR REPLACE VIEW pedidos_resumo AS
SELECT p.id, c.nome AS cliente, p.status, total_pedido(p.id) AS total,
       coalesce(string_agg(pr.nome, ', ' ORDER BY pr.nome), '(sem itens)') AS produtos
FROM pedidos p
JOIN clientes c ON c.id = p.cliente_id
LEFT JOIN itens_pedido i ON i.pedido_id = p.id
LEFT JOIN produtos pr ON pr.id = i.produto_id
GROUP BY p.id, c.nome, p.status;

SELECT * FROM pedidos_resumo ORDER BY id;
-- 1  | Ana Souza    | enviado  |  609.70 | Mouse sem fio, Teclado mecânico
-- 7  | Bruno Lima   | pendente |       0 | (sem itens)
-- 11 | Carla Mendes | pago     | 2098.90 | Cadeira ergonômica, Monitor 27 pol
-- ... (9 pedidos)

CREATE OR REPLACE FUNCTION impedir_estoque_negativo() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.estoque < 0 THEN
    RAISE EXCEPTION 'estoque insuficiente para o produto %', NEW.id;
  END IF;
  RETURN NEW;
END;
$$;

CREATE OR REPLACE TRIGGER trg_impedir_estoque_negativo
BEFORE UPDATE OF estoque ON produtos
FOR EACH ROW EXECUTE FUNCTION impedir_estoque_negativo();

UPDATE produtos SET estoque = -1 WHERE id = 3;
-- ERROR: estoque insuficiente para o produto 3
SELECT id, estoque FROM produtos WHERE id = 3;  -- continua 5
```

## Cena 2 — Transação: tudo ou nada (ACID)
BEGIN abre a transação; nada é definitivo até o COMMIT. ROLLBACK desfaz
tudo — é o que garante que uma venda pela metade nunca fique gravada.

```sql
BEGIN;
UPDATE produtos SET estoque = estoque - 2 WHERE id = 3;
SELECT id, nome, estoque FROM produtos WHERE id = 3;
-- 3 | Monitor 27 pol | 3   (só esta sessão enxerga)
ROLLBACK;

SELECT id, nome, estoque FROM produtos WHERE id = 3;
-- 3 | Monitor 27 pol | 5   (como se nada tivesse acontecido)
```

## Cena 3 — SAVEPOINT: desfazer só um pedaço
Dentro da transação dá para marcar pontos e voltar só até eles — útil
quando um item do carrinho falha e o resto pode continuar. Repare: depois
do erro, a transação fica abortada até o ROLLBACK TO SAVEPOINT.

```sql
BEGIN;
UPDATE produtos SET estoque = estoque - 1 WHERE id = 1;  -- teclado 12 -> 11
SAVEPOINT antes_do_erro;
UPDATE produtos SET estoque = -5 WHERE id = 3;
-- ERROR: estoque insuficiente para o produto 3
ROLLBACK TO SAVEPOINT antes_do_erro;
SELECT id, estoque FROM produtos WHERE id IN (1, 3) ORDER BY id;
-- 1 | 11   (a baixa do teclado sobreviveu)
-- 3 | 5
ROLLBACK;  -- desfaz o resto para não alterar a loja
```

## Cena 4 — Níveis de isolamento
O padrão do PostgreSQL é READ COMMITTED: cada comando enxerga o que foi
confirmado até ele começar. REPEATABLE READ congela a foto no início da
transação — a mesma consulta retorna o mesmo resultado até o COMMIT.

```sql
SHOW default_transaction_isolation;
-- read committed

-- Terminal A:
BEGIN ISOLATION LEVEL REPEATABLE READ;
SELECT estoque FROM produtos WHERE id = 3;  -- 5

-- Terminal B (enquanto A está aberta):
UPDATE produtos SET estoque = estoque + 10 WHERE id = 3;  -- confirma na hora

-- Terminal A de novo:
SELECT estoque FROM produtos WHERE id = 3;  -- ainda 5 (foto congelada)
COMMIT;
SELECT estoque FROM produtos WHERE id = 3;  -- agora 15

-- Terminal B desfaz para manter o estado da loja:
UPDATE produtos SET estoque = estoque - 10 WHERE id = 3;  -- volta a 5
```

## Cena 5 — SELECT FOR UPDATE: travar a linha
Quem vai alterar uma linha com base no valor atual trava a linha antes:
a outra sessão espera (ou desiste com NOWAIT). É o padrão para não vender
o mesmo monitor duas vezes.

```sql
-- Terminal A:
BEGIN;
SELECT id, estoque FROM produtos WHERE id = 3 FOR UPDATE;
-- 3 | 5   (linha travada até o COMMIT de A)

-- Terminal B:
BEGIN;
SELECT id FROM produtos WHERE id = 3 FOR UPDATE NOWAIT;
-- ERROR: could not obtain lock on row in relation "produtos"
ROLLBACK;

-- Terminal A conclui a venda:
UPDATE produtos SET estoque = estoque - 1 WHERE id = 3;
COMMIT;

-- Terminal B agora enxerga o novo estoque:
SELECT id, estoque FROM produtos WHERE id = 3;  -- 4

-- desfaz a baixa para manter o estado da loja:
UPDATE produtos SET estoque = estoque + 1 WHERE id = 3;  -- volta a 5
```

## Cena 6 — SKIP LOCKED: fila de pedidos sem briga
Com SKIP LOCKED, cada trabalhador pega o próximo pedido livre e pula os
travados — o padrão de fila de jobs dentro do próprio PostgreSQL.

```sql
-- Terminal A:
BEGIN;
SELECT id FROM pedidos
WHERE status = 'pendente'
ORDER BY id
FOR UPDATE SKIP LOCKED
LIMIT 1;
-- 7   (A pegou o pedido pendente do Bruno)

-- Terminal B, ao mesmo tempo:
BEGIN;
SELECT id FROM pedidos
WHERE status = 'pendente'
ORDER BY id
FOR UPDATE SKIP LOCKED
LIMIT 1;
-- (0 linhas: o único pendente está com A; B não espera nem duplica)

ROLLBACK;  -- nos dois terminais, para não alterar a loja
```

## Cena 7 — Deadlock: quando duas sessões se travam
A trava o produto 1 e quer o 2; B trava o 2 e quer o 1. O PostgreSQL
detecta o ciclo, mata uma das transações e a outra continua. A defesa é
travar sempre na mesma ordem (Cena 8).

```sql
-- Terminal A:                -- Terminal B:
BEGIN;                        BEGIN;
UPDATE produtos               UPDATE produtos
SET estoque = estoque         SET estoque = estoque
WHERE id = 1;                 WHERE id = 2;

UPDATE produtos               UPDATE produtos
SET estoque = estoque         SET estoque = estoque
WHERE id = 2;  -- espera B     WHERE id = 1;  -- espera A
-- ERROR: deadlock detected (numa das sessões)
-- DETAIL: Process ... waits for ShareLock on transaction ...
ROLLBACK;                     ROLLBACK;
```

## Cena 8 — Demo do episódio: transferência entre contas
Carteira dos clientes com saldo que nunca fica negativo. A função trava
as duas contas sempre na ordem do menor id — sem deadlock —, valida o
saldo e move o dinheiro numa transação só: ou transfere tudo, ou nada.

```sql
CREATE TABLE contas (
  cliente_id bigint PRIMARY KEY REFERENCES clientes(id),
  saldo numeric(12,2) NOT NULL CHECK (saldo >= 0)
);
INSERT INTO contas (cliente_id, saldo)
VALUES (1, 1000.00), (2, 500.00), (3, 2000.00);

CREATE OR REPLACE FUNCTION transferir(p_origem bigint, p_destino bigint, p_valor numeric)
RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
  v_saldo numeric;
BEGIN
  IF p_valor <= 0 THEN
    RAISE EXCEPTION 'valor invalido: %', p_valor;
  END IF;
  -- trava as duas linhas sempre na mesma ordem (menor id primeiro)
  PERFORM 1 FROM contas
  WHERE cliente_id IN (p_origem, p_destino)
  ORDER BY cliente_id
  FOR UPDATE;
  SELECT saldo INTO v_saldo FROM contas WHERE cliente_id = p_origem;
  IF v_saldo < p_valor THEN
    RAISE EXCEPTION 'saldo insuficiente: %', v_saldo;
  END IF;
  UPDATE contas SET saldo = saldo - p_valor WHERE cliente_id = p_origem;
  UPDATE contas SET saldo = saldo + p_valor WHERE cliente_id = p_destino;
END;
$$;

SELECT transferir(3, 1, 250.00);  -- Carla -> Ana
SELECT c.nome, ct.saldo
FROM contas ct JOIN clientes c ON c.id = ct.cliente_id
ORDER BY ct.cliente_id;
-- Ana Souza    | 1250.00
-- Bruno Lima   |  500.00
-- Carla Mendes | 1750.00

SELECT transferir(2, 1, 9999.00);
-- ERROR: saldo insuficiente: 500.00  (nada foi movido)
SELECT sum(saldo) AS total FROM contas;  -- 3500.00, sempre
```

## Cena 9 — Exercício e ponte
- Exercício: função `baixar_estoque(p_produto_id, p_quantidade)` que trava
  a linha com FOR UPDATE, valida a quantidade e dá baixa; testar com dois
  terminais disputando o último monitor.
- Ponte: "Módulo de SQL avançado fechado. No Episódio 9 começa o módulo de
  performance: índices — por que a consulta fica lenta quando a loja cresce
  e como o PostgreSQL acha uma linha entre milhões sem varrer a tabela."

## Prompt de foco (NotebookLM)
Mostre o SQL completo na tela em pelo menos 70% dos slides: a view
pedidos_resumo e a trigger de estoque negativo, o BEGIN/ROLLBACK do
monitor (estoque 5 -> 3 -> 5), o SAVEPOINT com o erro, os dois terminais
do REPEATABLE READ (5, 5, 15), o SELECT FOR UPDATE com o erro de NOWAIT,
o SKIP LOCKED pegando o pedido 7, o deadlock entre os produtos 1 e 2 e a
função transferir com os saldos Ana 1250.00, Bruno 500.00, Carla 1750.00
e o total 3500.00. Formato Explicativo, estilo Clássico, revisar notas
ligado.
