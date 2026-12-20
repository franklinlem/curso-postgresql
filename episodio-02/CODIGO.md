# Código — Episódio 2: Modelagem, tipos, constraints e relacionamentos da loja

Testado no frank-note (PostgreSQL 19.0, stack do episódio 1, banco `loja` com a tabela `produtos` já criada).

## Cena 1 — Da tabela solta ao modelo da loja
A loja ganha clientes, pedidos e itens. Relacionamentos: um cliente tem muitos pedidos; um pedido tem muitos produtos, e um produto está em muitos pedidos — o muitos-para-muitos vira a tabela `itens_pedido`.

## Cena 2 — `clientes`: UNIQUE e timestamptz
```sql
CREATE TABLE clientes (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  nome text NOT NULL,
  email text NOT NULL UNIQUE,
  criado_em timestamptz NOT NULL DEFAULT now()
);
```
- `UNIQUE`: e-mail não se repete — regra no banco, não só na aplicação.
- `timestamptz`: data/hora com fuso; `timestamp` sem fuso é armadilha clássica.

## Cena 3 — `pedidos`: chave estrangeira e CHECK
```sql
CREATE TABLE pedidos (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  cliente_id bigint NOT NULL REFERENCES clientes(id),
  status text NOT NULL DEFAULT 'pendente'
    CHECK (status IN ('pendente','pago','enviado','cancelado')),
  criado_em timestamptz NOT NULL DEFAULT now()
);
```
- `REFERENCES`: pedido sem cliente não existe.
- `CHECK`: status fora da lista é recusado pelo banco.

## Cena 4 — `itens_pedido`: muitos-para-muitos e chave composta
```sql
CREATE TABLE itens_pedido (
  pedido_id bigint NOT NULL REFERENCES pedidos(id) ON DELETE CASCADE,
  produto_id bigint NOT NULL REFERENCES produtos(id),
  quantidade int NOT NULL CHECK (quantidade > 0),
  preco_unitario numeric(10,2) NOT NULL CHECK (preco_unitario >= 0),
  PRIMARY KEY (pedido_id, produto_id)
);
```
- `preco_unitario` guarda o preço da venda: se o produto mudar de preço amanhã, o pedido antigo não muda.
- `ON DELETE CASCADE`: apagou o pedido, os itens vão junto. Sem cascade em `produto_id`: produto com histórico não some.

## Cena 5 — Populando e consultando com JOIN
```sql
INSERT INTO clientes (nome, email) VALUES
  ('Ana Souza', 'ana@exemplo.com'),
  ('Bruno Lima', 'bruno@exemplo.com')
RETURNING id, nome;

INSERT INTO pedidos (cliente_id, status) VALUES (1, 'pago')
RETURNING id, status;

INSERT INTO itens_pedido VALUES (1, 1, 1, 349.90), (1, 2, 2, 129.90);

SELECT c.nome, p.id AS pedido, pr.nome AS produto,
       i.quantidade, i.quantidade * i.preco_unitario AS subtotal
FROM pedidos p
JOIN clientes c ON c.id = p.cliente_id
JOIN itens_pedido i ON i.pedido_id = p.id
JOIN produtos pr ON pr.id = i.produto_id
ORDER BY pr.nome;
-- Ana Souza | 1 | Mouse sem fio    | 2 | 259.80
-- Ana Souza | 1 | Teclado mecânico | 1 | 349.90

SELECT sum(quantidade * preco_unitario) AS total
FROM itens_pedido WHERE pedido_id = 1;
-- 609.70
```

## Cena 6 — As constraints trabalhando (erros reais do teste)
```sql
INSERT INTO clientes (nome, email) VALUES ('Outra Ana', 'ana@exemplo.com');
-- ERROR: duplicate key value violates unique constraint "clientes_email_key"

INSERT INTO pedidos (cliente_id, status) VALUES (1, 'voando');
-- ERROR: violates check constraint "pedidos_status_check"

INSERT INTO pedidos (cliente_id) VALUES (999);
-- ERROR: violates foreign key constraint "pedidos_cliente_id_fkey"
-- Key (cliente_id)=(999) is not present in table "clientes".

INSERT INTO itens_pedido VALUES (1, 3, 0, 1199.00);
-- ERROR: violates check constraint "itens_pedido_quantidade_check"
```

## Cena 7 — Exercício e ponte
- Exercício: criar um pedido para o Bruno com o monitor, consultar o total com JOIN e tentar repetir um e-mail para ver o erro.
- Ponte: "Modelo pronto e protegido. No Episódio 3, CRUD de verdade: INSERT, SELECT, UPDATE e DELETE com WHERE, ORDER BY e LIMIT — sem apagar a tabela inteira sem querer."

## Prompt de foco (NotebookLM)
Mostre o código SQL completo na tela em pelo menos 70% dos slides: os três CREATE TABLE linha a linha, os INSERT com RETURNING, o JOIN de quatro tabelas e os quatro erros de constraint. Explique UNIQUE, CHECK, REFERENCES, chave composta e ON DELETE CASCADE com o exemplo da loja. Formato Explicativo, estilo Clássico, revisar notas ligado.
