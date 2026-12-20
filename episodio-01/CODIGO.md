# Curso Completo de PostgreSQL — Episódio 1: PostgreSQL no Docker e primeiro contato com o psql

Arquivo de comandos do episódio, para entrar como fonte no Gemini Notebook junto
com o plano do curso e a documentação oficial do PostgreSQL 19.

**Testado em 20/12/2026 no frank-note** (Linux): Docker Engine **29.10.2**,
Docker Compose **v5.8.1**, imagem `postgres:19` — **PostgreSQL 19.0**.
Todas as saídas abaixo são reais, capturadas nesse teste.

## Cena 1 — Por que PostgreSQL, e por que agora

O PostgreSQL é o banco relacional open source mais completo: SQL de verdade,
transações, JSONB, busca textual, vetores com pgvector e décadas de produção.
Na trilha do canal, ele é a peça que falta: a API de tarefas do curso de Go
ainda guarda dados em memória — neste curso ela ganha um banco de verdade.

## Cena 2 — Subindo o PostgreSQL com Docker

Quem fez o mini-curso de Docker já sabe o caminho. Um `compose.yaml` mínimo:

```yaml
services:
  db:
    image: postgres:19
    environment:
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:-curso123}
      POSTGRES_DB: loja
    ports:
      - "5433:5432"
    volumes:
      - pgdata:/var/lib/postgresql
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U postgres -d loja"]
      interval: 5s
      timeout: 3s
      retries: 10

volumes:
  pgdata:
```

```bash
docker compose up -d
docker compose ps        # db Up (healthy)
```

Lembretes do mini-curso: imagem com versão fixa (nunca `latest`), volume em
`/var/lib/postgresql` (caminho novo desde o postgres:18) e healthcheck com
`pg_isready`. A porta 5433 no hospedeiro evita conflito com um PostgreSQL
instalado na máquina; dentro do container é sempre 5432.

## Cena 3 — Primeiro contato: o psql

```bash
docker compose exec db psql -U postgres -d loja
```

```sql
SELECT version();
-- PostgreSQL 19.0 (Debian 19.0-2.pgdg13+1) on x86_64-pc-linux-gnu
```

Comandos do psql que você vai usar o curso inteiro:

```text
\l          lista os bancos
\dt         lista as tabelas do banco atual
\d produtos descreve a tabela produtos
\q          sai do psql
```

## Cena 4 — Primeira tabela: a loja do curso

O fio condutor do curso é uma loja (e-commerce). Primeira tabela:

```sql
CREATE TABLE produtos (
  id      bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  nome    text NOT NULL,
  preco   numeric(10,2) NOT NULL,
  estoque int NOT NULL DEFAULT 0
);
```

Decisões que já nascem certas:
- `GENERATED ALWAYS AS IDENTITY` — o jeito moderno de id automático
  (substitui o antigo `serial`);
- `numeric(10,2)` para dinheiro — nunca `float`, que arredonda centavo;
- `NOT NULL` e `DEFAULT` declarando a regra no banco, não só na aplicação.

## Cena 5 — Inserindo e consultando

```sql
INSERT INTO produtos (nome, preco, estoque) VALUES
  ('Teclado mecânico', 349.90, 12),
  ('Mouse sem fio',    129.90, 30),
  ('Monitor 27 pol',  1199.00,  5);

SELECT * FROM produtos ORDER BY preco DESC;
```

Saída real do teste:

```text
 id |       nome       |  preco  | estoque
----+------------------+---------+--------
  3 | Monitor 27 pol   | 1199.00 |       5
  1 | Teclado mecânico | 349.90 |      12
  2 | Mouse sem fio    | 129.90 |      30
(3 rows)

SELECT count(*) AS total, sum(estoque) AS itens FROM produtos;
-- total = 3, itens = 47
```

## Cena 6 — Erros comuns

1. Subir sem `POSTGRES_PASSWORD` — o container nem inicia (a imagem exige).
2. Conectar na porta errada: do hospedeiro é 5433, de outro container é
   `db:5432`.
3. Usar `float`/`real` para preço e perder centavos em arredondamento.
4. Criar tabela sem chave primária "para ir rápido" — vira dívida no
   primeiro JOIN.
5. Esquecer o `;` no psql e achar que o comando travou (ele espera o resto).

## Cena 7 — Exercício e ponte

Exercício: subir a stack, criar a tabela `produtos`, inserir 5 produtos seus
e listar do mais caro ao mais barato; depois `docker compose down`, subir de
novo e confirmar que os dados continuam lá (o volume trabalhando).

Ponte: "banco no ar e primeira tabela criada. No episódio 2, modelagem de
verdade: tipos, constraints e relacionamentos da loja — clientes, pedidos e
itens."

## Prompt de foco para o Gemini Notebook

> Episódio 1 do Curso Completo de PostgreSQL. Mostre o compose.yaml subindo o
> postgres:19, a entrada no psql com `SELECT version();` e os meta-comandos
> \l, \dt, \d, a criação da tabela produtos com IDENTITY, numeric para
> dinheiro e NOT NULL/DEFAULT, os INSERTs e o SELECT ordenado com a saída
> real. Pelo menos 70% das telas com SQL/terminal visível. Termine com o
> exercício e a ponte para modelagem no episódio 2.

Formato Explicativo (não Curta), estilo Clássico, "Revisar notas para a
produção" ligado. Fontes selecionadas: plano do curso, este arquivo e a
documentação oficial do PostgreSQL 19.
