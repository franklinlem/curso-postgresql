# Código — Episódio 17: PostgreSQL com Go — pgx e migrations

Testado no frank-note (PostgreSQL 19.0, stack `curso-postgresql-ep1`,
banco `loja`; programa Go compilado com Go 1.25 e pgx v5.14.1,
rodando contra a loja de verdade, duas vezes). Módulo 5, Produção.
Banco protegido, replicado — agora a aplicação fala com ele direito:
pool de conexões com `pgxpool`, queries parametrizadas que anulam
SQL injection, transação no código com rollback de verdade, scan de
`numeric`/`jsonb`/`timestamptz`, erro tratado pelo SQLSTATE e
migrations versionadas criando a tabela `tarefas` — a API de tarefas
do curso de Go saindo da memória para o PostgreSQL. Código completo
em `episodio-17/` no repositório (`main.go`, `go.mod`, `migrations/`).
Estado final: loja intacta (7 produtos / 9 pedidos / 1.000.000 em
`pedidos_historico` / 50.000 em `clientes_historico`), mais as tabelas
`tarefas` (3 linhas) e `schema_migrations` (2 versões) que ficam de
propósito como base do episódio 18 (deploy no Coolify e
monitoramento). Stack do curso parada com volume preservado.

## Cena 1 — Revisão do exercício do episódio 16
A role `replicador` com `REPLICATION LOGIN` faz o `pg_basebackup`
sem superusuário: 276 MB em 6,7 s, direto da role dedicada. Dentro
do container a conexão local é `trust`; em produção entram a linha
`host replication replicador ... scram-sha-256` no `pg_hba.conf` e
senha na role — o princípio é o mesmo do episódio 15: cada tarefa
com a menor permissão possível. O dump agendado com restore de
teste conferindo as quatro contagens (7, 9, 1.000.000, 50.000) é a
outra metade do exercício.

```sql
CREATE ROLE replicador REPLICATION LOGIN;
SELECT rolname, rolreplication FROM pg_roles
WHERE rolname = 'replicador';
-- replicador | t
```

```bash
pg_basebackup -U replicador -h /var/run/postgresql \
  -D /tmp/base-replicador -Fp -Xs -P
# 266532/266532 kB (100%), 1/1 tablespace   (6,7 s, 276 MB)
```

## Cena 2 — pgx e pool de conexões: DATABASE_URL fora do código
O driver é o **pgx** (`github.com/jackc/pgx/v5`), o padrão do
ecossistema Go para PostgreSQL: nativo, rápido e com tipos do banco
mapeados. Abrir conexão por requisição é caro (TCP + autenticação +
processo no servidor); o `pgxpool` mantém um conjunto reaproveitável
e limitado — `MaxConns` é também proteção do banco contra a própria
aplicação. A senha nunca vai no código: entra pela variável de
ambiente `DATABASE_URL`.

```bash
go mod init github.com/franklinlem/curso-postgresql/episodio-17
go get github.com/jackc/pgx/v5
DATABASE_URL='postgres://postgres:senha@localhost:5433/loja?sslmode=disable' go run .
```

```go
cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
cfg.MaxConns = 5
cfg.MinConns = 1
cfg.MaxConnLifetime = 30 * time.Minute
pool, err := pgxpool.NewWithConfig(ctx, cfg)
err = pool.Ping(ctx)
```

```text
conectado: PostgreSQL 19.0 (Debian 19.0-2.pgdg13+1), pool MaxConns=5
```

## Cena 3 — Query parametrizada: SQL injection não passa
O valor vai **separado** do SQL, no placeholder `$1` — o banco
recebe o comando e o dado em canais diferentes, então texto do
usuário nunca vira comando. A tentativa clássica `' OR 1=1 --`
procura um produto com esse nome literal e não acha nenhum.
Concatenar string em SQL (`"WHERE nome = '" + termo + "'"`) é o erro
que abre a porta; com pgx, parametrizar é o caminho natural.

```go
err := pool.QueryRow(ctx,
    "SELECT nome, preco FROM produtos WHERE nome = $1",
    termo).Scan(&nome, &preco)
```

```text
busca "Teclado mecânico": Teclado mecânico, R$ 349.90
busca "' OR 1=1 --": nenhum produto
```

## Cena 4 — Scan de tipos: numeric, jsonb e timestamptz
Dinheiro não se guarda em `float`: `numeric(10,2)` chega como
`pgtype.Numeric`, exato, e só vira `float64` na hora de exibir. O
`jsonb` de atributos (episódio 12) chega como bytes e vira
`map[string]any`; `timestamptz` vira `time.Time` já no fuso certo.
E o `defer rows.Close()`: esquecer de fechar segura a conexão do
pool até o timeout — vazamento clássico que derruba API em produção.

```go
rows, err := pool.Query(ctx, `
    SELECT id, nome, preco, atributos, atualizado_em
    FROM produtos ORDER BY id LIMIT 3`)
defer rows.Close()
for rows.Next() {
    var preco pgtype.Numeric
    var atributosJSON []byte
    var atualizadoEm time.Time
    rows.Scan(&id, &nome, &preco, &atributosJSON, &atualizadoEm)
    var atributos map[string]any
    json.Unmarshal(atributosJSON, &atributos)
}
```

```text
#1 Teclado mecânico R$ 349.90 marca=KeyPro atualizado=2026-12-24
#2 Mouse sem fio R$ 129.90 marca=KeyPro atualizado=2026-12-24
#3 Monitor 27 pol R$ 1199.00 marca=ViewMax atualizado=2026-12-24
```

## Cena 5 — INSERT ... RETURNING e erro pelo SQLSTATE
O `RETURNING id` do episódio 3 devolve a chave gerada na mesma ida
ao banco. E erro de banco se trata pelo **código** (SQLSTATE), não
pelo texto da mensagem: `23505` é `unique_violation` — e-mail
repetido vira resposta amigável da API, não erro 500. O
`errors.As` extrai o `*pgconn.PgError` com código e constraint.

```go
err := pool.QueryRow(ctx, `
    INSERT INTO clientes (nome, email)
    VALUES ($1, $2) RETURNING id`,
    "Duda Teste", "duda@exemplo.com").Scan(&id)

// segunda tentativa, mesmo e-mail:
var pgErr *pgconn.PgError
if errors.As(err, &pgErr) {
    fmt.Printf("duplicado tratado: SQLSTATE %s (%s)\n",
        pgErr.Code, pgErr.ConstraintName)
}
```

```text
cliente inserido: id=4
duplicado tratado: SQLSTATE 23505 (clientes_email_key)
```

Detalhe que aparece na segunda execução do programa: o próximo
cliente é `id=6`, não 5 — a sequence consumiu o 5 na tentativa que
falhou. Sequence não volta atrás, e id com buraco é normal.

## Cena 6 — Transação no código: pedido, item e estoque, ou nada
O episódio 8, agora em Go: `pool.Begin`, `SELECT ... FOR UPDATE`
travando a linha do produto, INSERT do pedido, INSERT do item,
baixa de estoque e `Commit`. O `defer tx.Rollback(ctx)` é a rede de
segurança: qualquer retorno de erro desfaz tudo, e depois do Commit
ele vira no-op. A prova: pedir 999 mouses com 26 em estoque é
recusado e **nenhum pedido fica para trás** — a contagem volta aos 9
originais depois da limpeza da demo.

```go
tx, err := pool.Begin(ctx)
defer tx.Rollback(ctx) // no-op depois do Commit

err = tx.QueryRow(ctx, `
    SELECT preco, estoque FROM produtos
    WHERE id = $1 FOR UPDATE`, produtoID).Scan(&preco, &estoque)
if estoque < qtd {
    return 0, fmt.Errorf("estoque insuficiente: %d < %d",
        estoque, qtd)
}
// INSERT pedidos RETURNING id, INSERT itens_pedido,
// UPDATE produtos SET estoque = estoque - $2
return pedidoID, tx.Commit(ctx)
```

```text
pedido 18 criado, estoque do mouse baixou
pedido de 999 mouses recusado: estoque insuficiente: 26 < 999
pedidos após o rollback: 10 (9 originais + 1 da demo, apagado na limpeza)
```

## Cena 7 — Pool sob concorrência: 50 goroutines, 5 conexões
Cinquenta goroutines contando 1 milhão de linhas ao mesmo tempo,
com o pool limitado a 5 conexões: ninguém abre conexão nova por
query, a fila é do pool e o banco respira. `pool.Stat()` mostra o
uso real — 5 conexões no total, 63 aquisições acumuladas do programa
inteiro. Dimensionar `MaxConns` é achar o ponto entre paralelismo da
aplicação e o custo de cada conexão no servidor; 100 conexões por
instância com 10 instâncias são 1.000 processos no PostgreSQL.

```go
var wg sync.WaitGroup
for i := 0; i < 50; i++ {
    wg.Add(1)
    go func() {
        defer wg.Done()
        var total int
        pool.QueryRow(ctx,
            "SELECT count(*) FROM pedidos_historico").Scan(&total)
    }()
}
wg.Wait()
stat := pool.Stat()
```

```text
50 counts de 1M de linhas em 4.047s; pool: 5 conexões, 63 aquisições
```

## Cena 8 — Migrations versionadas: a API de tarefas ganha banco
Schema também é código: arquivos numerados, aplicados **uma única
vez**, cada um dentro de transação e registrado em
`schema_migrations`. Rodar o programa de novo não reaplica nada —
idempotência é o requisito. Os arquivos vão embutidos no binário com
`//go:embed`, então o deploy leva o schema junto. Ferramentas como
golang-migrate e goose fazem o mesmo com mais recursos (inclusive o
`down`); aqui o runner mínimo mostra o mecanismo sem mágica. A
`0001` cria `tarefas`, a `0002` adiciona `prioridade` com CHECK e o
índice parcial de pendentes do episódio 9.

```sql
-- migrations/0001_criar_tarefas.up.sql
CREATE TABLE tarefas (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    titulo     text NOT NULL,
    concluida  boolean NOT NULL DEFAULT false,
    criado_em  timestamptz NOT NULL DEFAULT now()
);

-- migrations/0002_tarefas_prioridade.up.sql
ALTER TABLE tarefas
    ADD COLUMN prioridade integer NOT NULL DEFAULT 0
    CHECK (prioridade BETWEEN 0 AND 3);
CREATE INDEX tarefas_pendentes_idx
    ON tarefas (criado_em) WHERE NOT concluida;
```

```go
//go:embed migrations/*.up.sql
var migrationsFS embed.FS
// para cada arquivo, em ordem: se a versão já está em
// schema_migrations, pula; senão aplica e registra na mesma tx
```

```text
migration 0001_criar_tarefas: aplicada
migration 0002_tarefas_prioridade: aplicada
tarefa pendente #2 [P2] Versionar migrations
tarefa pendente #3 [P1] Deploy no Coolify
```

Segunda execução do programa, provando a idempotência:

```text
migration 0001_criar_tarefas: já aplicada, pulando
migration 0002_tarefas_prioridade: já aplicada, pulando
```

## Cena 9 — Context com timeout e os erros que derrubam API
Toda chamada recebe `context.Context`: com timeout, a query lenta é
cancelada **no banco**, não só abandonada no cliente — a conexão
volta para o pool em 200 ms em vez de ficar presa 2 segundos (ou 2
minutos). Os outros clássicos: esquecer `rows.Close()` (cena 4),
senha hardcoded em vez de `DATABASE_URL` (cena 2), concatenar SQL
(cena 3), tratar erro pelo texto da mensagem (cena 5) e pool sem
limite estourando o `max_connections` do servidor (cena 7).

```go
ctxTimeout, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
defer cancel()
_, err := pool.Exec(ctxTimeout, "SELECT pg_sleep(2)")
```

```text
pg_sleep(2) com timeout de 200ms: erro em 200ms (true)
```

## Cena 10 — Limpeza, exercício e ponte
A demo se desfaz: cliente de teste apagado, pedido da demo apagado
com cascade nos itens e estoque do mouse devolvido a 28, role
`replicador` removida. Ficam de propósito `tarefas` e
`schema_migrations` — são a base do episódio final. Loja conferida
intacta nas quatro contagens de sempre.

```sql
SELECT (SELECT count(*) FROM produtos)  AS produtos,   -- 7
       (SELECT count(*) FROM pedidos)   AS pedidos,    -- 9
       (SELECT count(*) FROM pedidos_historico)  AS hist,     -- 1000000
       (SELECT count(*) FROM clientes_historico) AS cli_hist; -- 50000
SELECT count(*) FROM tarefas;            -- 3
SELECT count(*) FROM schema_migrations;  -- 2
```

- Exercício: crie a migration `0003` adicionando a coluna
  `prazo date` em `tarefas` (com o arquivo `.down.sql`
  correspondente), rode o programa duas vezes e confirme que ela
  aplica uma vez só. Depois adicione uma função
  `concluirTarefa(ctx, pool, id)` com UPDATE parametrizado e
  RETURNING, tratando `pgx.ErrNoRows` quando o id não existir.
- Ponte: "A aplicação fala com o banco direito e o schema é
  versionado: no Episódio 18, o projeto final — deploy da stack no
  Coolify, variáveis de ambiente, pg_stat_statements, logs de query
  lenta e o checklist de produção."

## Prompt de foco (NotebookLM)
Mostre o código Go, o SQL e as saídas completas na tela em pelo
menos 70% dos slides: a role replicador fazendo pg_basebackup de
276 MB em 6,7 s sem superusuário, o pgxpool com MaxConns 5 e a
DATABASE_URL fora do código conectando no PostgreSQL 19.0, a busca
parametrizada achando o Teclado mecânico a R$ 349.90 e a tentativa
' OR 1=1 -- retornando nenhum produto, o scan de numeric, jsonb com
marca KeyPro e ViewMax e timestamptz nos três primeiros produtos, o
INSERT RETURNING gerando id=4 e o duplicado tratado pelo SQLSTATE
23505 na constraint clientes_email_key, a transação com FOR UPDATE
criando o pedido 18 e o pedido de 999 mouses recusado com estoque
insuficiente 26 menor que 999 sem deixar rastro, as 50 goroutines
contando 1 milhão de linhas em 4.047s com 5 conexões e 63
aquisições no pool, as migrations 0001 e 0002 aplicadas e na segunda
execução puladas como já aplicadas, as tarefas pendentes Versionar
migrations P2 e Deploy no Coolify P1, o pg_sleep de 2 segundos
cancelado pelo context em 200ms, e a limpeza com a loja intacta em
7, 9, 1.000.000 e 50.000 mais tarefas e schema_migrations ficando
para o episódio final. Formato Explicativo, estilo Clássico, revisar
notas ligado.
