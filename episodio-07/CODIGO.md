# Código — Episódio 7: Views, funções PL/pgSQL e triggers

Testado no frank-note (PostgreSQL 19.0, banco `loja` no estado final do episódio 6:
7 pedidos pagos/enviados, receita out 509.70 / nov 2098.90 / dez 3760.22).
Estado final: views `relatorio_mensal` e `receita_por_cliente`, funções
`total_pedido` e `aplicar_desconto`, tabela `auditoria_precos` com trigger,
coluna `produtos.atualizado_em` com trigger e view materializada
`receita_por_categoria` — base do episódio 8.

## Cena 1 — Revisão do exercício do episódio 6
Receita por categoria com FILTER pago x enviado (resumo; o relatório mensal
completo vira view na Cena 2).

```sql
SELECT pr.categoria,
       sum(i.quantidade * i.preco_unitario) FILTER (WHERE p.status = 'pago') AS pago,
       sum(i.quantidade * i.preco_unitario) FILTER (WHERE p.status = 'enviado') AS enviado
FROM itens_pedido i
JOIN produtos pr ON pr.id = i.produto_id
JOIN pedidos p ON p.id = i.pedido_id
WHERE p.status IN ('pago', 'enviado')
GROUP BY pr.categoria
ORDER BY pr.categoria;
```

## Cena 2 — VIEW: salvar o relatório mensal do episódio 6
View é uma consulta com nome: não guarda dados, roda na hora sobre as tabelas.
`CREATE OR REPLACE` permite evoluir a definição sem derrubar quem usa.

```sql
CREATE OR REPLACE VIEW relatorio_mensal AS
SELECT date_trunc('month', p.criado_em)::date AS mes,
       count(DISTINCT p.id) AS pedidos,
       sum(i.quantidade * i.preco_unitario) AS receita
FROM pedidos p
JOIN itens_pedido i ON i.pedido_id = p.id
WHERE p.status IN ('pago', 'enviado')
GROUP BY 1;

SELECT * FROM relatorio_mensal ORDER BY mes;
-- 2026-10-01 | 1 |  509.70
-- 2026-11-01 | 2 | 2098.90
-- 2026-12-01 | 4 | 3760.22

CREATE OR REPLACE VIEW receita_por_cliente AS
SELECT c.id, c.nome,
       count(DISTINCT p.id) FILTER (WHERE p.status IN ('pago', 'enviado')) AS pedidos_validos,
       coalesce(sum(i.quantidade * i.preco_unitario)
                FILTER (WHERE p.status IN ('pago', 'enviado')), 0) AS receita
FROM clientes c
LEFT JOIN pedidos p ON p.cliente_id = c.id
LEFT JOIN itens_pedido i ON i.pedido_id = p.id
GROUP BY c.id, c.nome;

SELECT * FROM receita_por_cliente ORDER BY receita DESC;
-- 3 | Carla Mendes | 3 | 2608.60
-- 2 | Bruno Lima   | 2 | 1908.80
-- 1 | Ana Souza    | 3 | 1851.42
```

## Cena 3 — Função SQL: total do pedido
Função em linguagem SQL, marcada STABLE (só lê, mesmo resultado dentro da
mesma consulta) — o otimizador pode embutir a chamada no plano.

```sql
CREATE OR REPLACE FUNCTION total_pedido(p_pedido_id bigint)
RETURNS numeric
LANGUAGE sql
STABLE
AS $$
  SELECT coalesce(sum(quantidade * preco_unitario), 0)
  FROM itens_pedido
  WHERE pedido_id = p_pedido_id;
$$;

SELECT id, total_pedido(id) AS total FROM pedidos ORDER BY id;
-- 1 | 609.70   7 | 0   8 | 0   10 | 709.80   11 | 2098.90
-- 12 | 341.82  13 | 509.70   14 | 1199.00   15 | 899.90
```
Pedidos 7 e 8 retornam 0: são o pendente e o pago sem itens dos episódios 3–4.

## Cena 4 — Função PL/pgSQL: desconto com validação
PL/pgSQL é a linguagem procedural: variáveis, IF, exceção e retorno de linhas
afetadas. O teste roda dentro de transação com ROLLBACK para não alterar os
preços da loja.

```sql
CREATE OR REPLACE FUNCTION aplicar_desconto(p_categoria text, p_percentual numeric)
RETURNS integer
LANGUAGE plpgsql
AS $$
DECLARE
  v_linhas integer;
BEGIN
  IF p_percentual <= 0 OR p_percentual >= 100 THEN
    RAISE EXCEPTION 'percentual invalido: %', p_percentual;
  END IF;
  UPDATE produtos
  SET preco = round(preco * (1 - p_percentual / 100), 2)
  WHERE categoria = p_categoria;
  GET DIAGNOSTICS v_linhas = ROW_COUNT;
  RETURN v_linhas;
END;
$$;

BEGIN;
SELECT aplicar_desconto('periféricos', 10) AS produtos_atualizados;  -- 5
SELECT nome, preco FROM produtos
WHERE categoria = 'periféricos' ORDER BY preco DESC;
-- Headset gamer 413.91 | Teclado mecânico 314.91 | Webcam HD 224.91
-- Teclado ABNT2 153.82 | Mouse sem fio 116.91
ROLLBACK;

SELECT aplicar_desconto('periféricos', 150);
-- ERROR: percentual invalido: 150
```

## Cena 5 — Trigger de auditoria de preços
Trigger AFTER UPDATE OF preco: toda mudança de preço grava o antes/depois.
OLD e NEW são as versões da linha; `IS DISTINCT FROM` trata NULL direito.

```sql
CREATE TABLE auditoria_precos (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  produto_id bigint NOT NULL REFERENCES produtos(id),
  preco_antigo numeric(10,2) NOT NULL,
  preco_novo numeric(10,2) NOT NULL,
  alterado_em timestamptz NOT NULL DEFAULT now()
);

CREATE OR REPLACE FUNCTION auditar_preco() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.preco IS DISTINCT FROM OLD.preco THEN
    INSERT INTO auditoria_precos (produto_id, preco_antigo, preco_novo)
    VALUES (OLD.id, OLD.preco, NEW.preco);
  END IF;
  RETURN NEW;
END;
$$;

CREATE OR REPLACE TRIGGER trg_auditar_preco
AFTER UPDATE OF preco ON produtos
FOR EACH ROW EXECUTE FUNCTION auditar_preco();

UPDATE produtos SET preco = 139.90 WHERE id = 2;  -- mouse sobe
UPDATE produtos SET preco = 129.90 WHERE id = 2;  -- e volta

SELECT produto_id, preco_antigo, preco_novo FROM auditoria_precos ORDER BY id;
-- 2 | 129.90 | 139.90
-- 2 | 139.90 | 129.90
```

## Cena 6 — Trigger BEFORE: atualizado_em automático
BEFORE UPDATE pode mexer na linha antes de gravar: é o padrão para carimbo
de atualização que a aplicação não precisa lembrar de preencher.

```sql
ALTER TABLE produtos
  ADD COLUMN atualizado_em timestamptz NOT NULL DEFAULT now();

CREATE OR REPLACE FUNCTION tocar_atualizado_em() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  NEW.atualizado_em = now();
  RETURN NEW;
END;
$$;

CREATE OR REPLACE TRIGGER trg_produtos_atualizado_em
BEFORE UPDATE ON produtos
FOR EACH ROW EXECUTE FUNCTION tocar_atualizado_em();

UPDATE produtos SET estoque = estoque WHERE id = 1;
SELECT id, nome, atualizado_em FROM produtos WHERE id = 1;
```

## Cena 7 — View materializada: quando a consulta é pesada
Diferente da view comum, a materializada guarda o resultado em disco e só
atualiza no REFRESH — troca frescor por velocidade de leitura.

```sql
CREATE MATERIALIZED VIEW receita_por_categoria AS
SELECT pr.categoria,
       sum(i.quantidade * i.preco_unitario) AS receita
FROM itens_pedido i
JOIN produtos pr ON pr.id = i.produto_id
JOIN pedidos p ON p.id = i.pedido_id
WHERE p.status IN ('pago', 'enviado')
GROUP BY pr.categoria;

SELECT * FROM receita_por_categoria ORDER BY receita DESC;
-- vídeo       | 2398.00
-- periféricos | 2171.02
-- móveis      | 1799.80

REFRESH MATERIALIZED VIEW receita_por_categoria;
```

## Cena 8 — Exercício e ponte
- Exercício: view `pedidos_resumo` com cliente, total (usando total_pedido) e
  string_agg dos produtos; trigger que impede estoque negativo com
  RAISE EXCEPTION.
- Ponte: "Views e triggers prontos. No Episódio 8, transações, isolamento e
  locks: o que acontece quando duas sessões mexem no mesmo estoque ao mesmo
  tempo — e como o PostgreSQL resolve sem você perder venda."

## Prompt de foco (NotebookLM)
Mostre o SQL completo na tela em pelo menos 70% dos slides: a view do
relatório mensal, a view receita_por_cliente, a função total_pedido, a função
PL/pgSQL aplicar_desconto com o erro de percentual inválido, a trigger de
auditoria de preços com OLD/NEW, a trigger de atualizado_em e a view
materializada com REFRESH. Use os números reais da loja (receita por cliente
Carla 2608.60, Bruno 1908.80, Ana 1851.42). Formato Explicativo, estilo
Clássico, revisar notas ligado.
