# Código — Episódio 18: Projeto final — produção com Coolify e monitoramento

Testado no frank-note (PostgreSQL 19.0, stack `curso-postgresql-ep1`,
banco `loja`; API Go compilada com pgx v5.14.1 e executada contra a
loja de verdade). Módulo 5, Produção — episódio final do curso. A API
de tarefas do curso de Go, que no episódio 17 ganhou banco e
migrations, agora ganha forma de produção: compose com healthcheck e
`depends_on` condicional, Dockerfile multi-stage, variáveis de
ambiente fora do código, deploy no Coolify passo a passo,
monitoramento com `pg_stat_activity`, log de query lenta de verdade,
`pg_stat_statements`, backup agendado e o checklist de produção.
Honestidade de bastidor: o deploy no Coolify é demonstrado localmente
(compose, healthcheck respondendo, logs) — nada foi publicado nos
servidores do Franklin para gravar o episódio. Estado final: demo
desfeita, loja intacta (7 produtos / 9 pedidos / 1.000.000 em
`pedidos_historico` / 50.000 em `clientes_historico`), `tarefas` com
3 linhas e `schema_migrations` com 2 versões, stack do curso parada
com volume preservado.

## Cena 1 — Revisão do exercício do episódio 17
A migration `0003` adiciona `prazo date` em `tarefas` e se registra
em `schema_migrations` na mesma transação — rodar de novo não
reaplica. O `.down.sql` desfaz. E a `concluirTarefa` vira endpoint da
API final: UPDATE parametrizado com RETURNING e `pgx.ErrNoRows`
virando 404, não 500.

```sql
-- migrations/0003_tarefas_prazo.up.sql
ALTER TABLE tarefas ADD COLUMN prazo date;

-- migrations/0003_tarefas_prazo.down.sql
ALTER TABLE tarefas DROP COLUMN prazo;
```

```text
id|bigint
titulo|text
concluida|boolean
criado_em|timestamp with time zone
prioridade|integer
prazo|date
0003_tarefas_prazo registrada em schema_migrations
```

```go
err = pool.QueryRow(ctx, `
    UPDATE tarefas SET concluida = true WHERE id = $1
    RETURNING id, titulo, concluida, prioridade`, id).
    Scan(&t.ID, &t.Titulo, &t.Concluida, &t.Prioridade)
if errors.Is(err, pgx.ErrNoRows) {
    http.Error(w, `{"erro":"tarefa nao encontrada"}`,
        http.StatusNotFound)
    return
}
```

## Cena 2 — A stack de produção: compose com healthcheck
Dois serviços e uma rede interna: o banco **não** publica porta para
fora (só a API fala com ele, pelo nome `db`), a API só sobe quando o
healthcheck do banco responde `healthy` — `depends_on` sem
`condition` só espera o container iniciar, não o PostgreSQL aceitar
conexão. `restart: unless-stopped` nos dois, volume nomeado para os
dados sobreviverem a redeploy, e senha vindo de variável de ambiente,
nunca do arquivo versionado.

```yaml
services:
  db:
    image: postgres:19
    restart: unless-stopped
    environment:
      POSTGRES_DB: loja
      POSTGRES_USER: loja_app
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:?defina a senha}
    volumes:
      - pgdata:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U loja_app -d loja"]
      interval: 5s
      timeout: 3s
      retries: 10
    # sem "ports": o banco não fica exposto para fora

  api:
    build: .
    restart: unless-stopped
    environment:
      DATABASE_URL: postgres://loja_app:${POSTGRES_PASSWORD}@db:5432/loja?sslmode=disable
      PORT: "8080"
    ports:
      - "8080:8080"
    depends_on:
      db:
        condition: service_healthy

volumes:
  pgdata:
```

Na stack do curso o healthcheck já existia e respondeu de verdade:

```text
health=healthy
/var/run/postgresql:5432 - accepting connections
```

## Cena 3 — Dockerfile multi-stage e segredos fora do código
A imagem final não leva o compilador: o primeiro estágio compila o
binário estático, o segundo é um Alpine mínimo rodando como usuário
sem privilégio. Segredo entra por variável de ambiente — no Coolify,
pela tela de Environment Variables; no repositório, só o
`.env.example` com os nomes, sem valores.

```dockerfile
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /api-tarefas .

FROM alpine:3.22
RUN adduser -D app
USER app
COPY --from=build /api-tarefas /api-tarefas
EXPOSE 8080
ENTRYPOINT ["/api-tarefas"]
```

```bash
# .env.example — copie para .env e preencha; nunca versione o .env
POSTGRES_PASSWORD=troque-esta-senha
```

## Cena 4 — A API no ar: healthcheck e tarefas de verdade
O `/healthz` não responde "ok" de mentira: ele faz `pool.Ping` com
timeout de 2 segundos e só então devolve 200 — é esse endpoint que o
Coolify (e qualquer balanceador) usa para saber se a instância está
viva **e** falando com o banco. Saídas reais do teste contra a loja:

```text
api de tarefas ouvindo na porta 8080
GET  /healthz            200 {"banco":"ok","status":"ok"}
GET  /tarefas            200 [{"id":1,"titulo":"Estudar pgx","concluida":true,"prioridade":3},
                              {"id":2,"titulo":"Versionar migrations","concluida":false,"prioridade":2},
                              {"id":3,"titulo":"Deploy no Coolify","concluida":false,"prioridade":1}]
POST /tarefas/3/concluir 200 {"id":3,"titulo":"Deploy no Coolify","concluida":true,"prioridade":1}
POST /tarefas/999/concluir 404 {"erro":"tarefa nao encontrada"}
```

A tarefa 3, "Deploy no Coolify", concluída pela própria API — e
reaberta na limpeza da demo, para o estado final ficar como estava.

## Cena 5 — Deploy no Coolify, passo a passo
O Coolify lê o mesmo compose do episódio: nada de formato especial.
O caminho honesto, sem mágica:

1. **New Resource → Docker Compose** e aponte para o repositório do
   episódio (ou cole o compose na tela).
2. **Environment Variables**: cadastre `POSTGRES_PASSWORD` com uma
   senha forte gerada na hora — ela nunca passa pelo Git.
3. **Domínio**: associe o domínio ao serviço `api`, porta 8080; o
   Coolify emite o certificado e o Traefik faz o proxy. O serviço
   `db` fica sem domínio e sem porta pública.
4. **Healthcheck**: aponte para `/healthz` da API; deploy novo só
   recebe tráfego quando ele responde 200.
5. **Deploy** e acompanhe os logs dos dois serviços: primeiro o `db`
   fica `healthy`, depois a API sobe e imprime "ouvindo na porta
   8080". Se a API subir antes do banco, o `depends_on` condicional
   da cena 2 é o que faltou.
6. **Redeploy** a cada push: o volume `pgdata` persiste, as
   migrations rodam na subida e o schema acompanha o código.

## Cena 6 — Monitoramento: quem está conectado e quanto ocupa
Três perguntas, três consultas. `pg_stat_activity` mostra as sessões
e o estado de cada uma (`active`, `idle`, `idle in transaction` —
esse último segurando lock é o vilão clássico); o tamanho do banco e
das maiores tabelas sai de `pg_database_size` e
`pg_total_relation_size`. Números reais da loja do curso:

```sql
SELECT state, count(*) FROM pg_stat_activity
WHERE datname = current_database() GROUP BY state;
-- active | 1

SELECT pg_size_pretty(pg_database_size(current_database()));
-- 237 MB

SELECT relname, pg_size_pretty(pg_total_relation_size(oid))
FROM pg_class
WHERE relkind = 'r' AND relnamespace = 'public'::regnamespace
ORDER BY pg_total_relation_size(oid) DESC LIMIT 5;
-- pedidos_historico  | 225 MB
-- clientes_historico | 4064 kB
-- produtos           | 96 kB
-- tarefas            | 48 kB
-- clientes           | 48 kB
```

Os 225 MB são o milhão de linhas do episódio 9 — tamanho de tabela
com índice incluso é o número que importa para disco e backup.
`max_connections` padrão é 100: com o pool limitado a 5 por instância
(episódio 17), dá para escalar a API sem estourar o banco.

## Cena 7 — Query lenta no log e pg_stat_statements
`log_min_duration_statement` faz o servidor registrar toda query
acima do limite — em produção, 500 ms ou 1 s é um bom começo; aqui,
100 ms para a demo aparecer. O log real do teste:

```sql
SET log_min_duration_statement = 100;  -- ms, nesta sessão
SELECT pg_sleep(0.3);
```

```text
LOG:  duration: 301.156 ms  statement: SET log_min_duration_statement=100; SELECT pg_sleep(0.3); ...
```

Para valer para o banco inteiro: `ALTER DATABASE loja SET
log_min_duration_statement = 500;` (sessões novas já nascem com o
limite). E o `pg_stat_statements` acumula estatísticas por query
normalizada — as mais chamadas, as mais lentas no total — mas exige
dois passos: carregar no `shared_preload_libraries` (reinicia o
servidor) e `CREATE EXTENSION pg_stat_statements;`. Na imagem
`postgres:19` ele já vem disponível (versão 1.13 conferida em
`pg_available_extensions`), só não vem ligado:

```yaml
# no serviço db do compose
command: >
  postgres
  -c shared_preload_libraries=pg_stat_statements
  -c log_min_duration_statement=500
```

```sql
CREATE EXTENSION pg_stat_statements;
SELECT calls, round(mean_exec_time::numeric, 2) AS media_ms,
       left(query, 60) AS query
FROM pg_stat_statements ORDER BY total_exec_time DESC LIMIT 5;
```

## Cena 8 — Backup agendado: o episódio 16 virando rotina
Backup que depende de alguém lembrar não é backup. O `pg_dump` em
formato customizado da loja inteira levou 4,4 s e gerou 20 MB — com
`pg_restore -l` conferindo o conteúdo sem restaurar. Em produção:
agende (cron do servidor ou scheduled task do Coolify), guarde fora
da máquina do banco e **teste o restore** de tempos em tempos —
backup nunca restaurado é só uma esperança com extensão `.dump`.

```bash
pg_dump -U loja_app -Fc -f /backups/loja-$(date +%F).dump loja
pg_restore -l /backups/loja-2026-12-28.dump | tail -3
# ... FK CONSTRAINT public itens_pedido ...
# ... MATERIALIZED VIEW DATA public receita_por_categoria ...
```

```cron
# todo dia às 3h, mantendo os últimos 7 dias
0 3 * * * pg_dump -U loja_app -Fc -f /backups/loja-$(date +\%F).dump loja && find /backups -name 'loja-*.dump' -mtime +7 -delete
```

## Cena 9 — Checklist de produção
O resumo dos 18 episódios em uma lista conferível antes de abrir
para o mundo:

- [ ] Senha forte por variável de ambiente, fora do Git (cenas 2–3)
- [ ] Banco sem porta pública; só a API exposta, atrás de HTTPS
- [ ] Usuário da aplicação com o menor privilégio (episódio 15),
      nada de superusuário na `DATABASE_URL`
- [ ] Pool limitado e timeout em toda query (episódio 17)
- [ ] Migrations versionadas rodando no deploy (episódio 17)
- [ ] Healthcheck de verdade, com Ping no banco (cena 4)
- [ ] Log de query lenta ligado e `pg_stat_statements` ativo (cena 7)
- [ ] Backup agendado, fora da máquina, com restore testado (cena 8)
- [ ] Alerta de disco: tabela que cresce sem VACUUM enche o volume
      (episódio 11)
- [ ] Atualizações: imagem `postgres:19` recebe correções — redeploy
      periódico, e major nova só com `pg_upgrade` planejado

## Cena 10 — Encerramento do curso e próximos passos
Dezoito episódios depois: a loja nasceu no Docker (ep. 1), ganhou
modelagem e constraints (2), CRUD (3), JOINs (4), CTEs e window
functions (5), datas e agregações (6), views e triggers (7),
transações (8), índices (9), EXPLAIN (10), VACUUM (11), JSONB (12),
busca textual (13), vetores com pgvector (14), permissões e RLS
(15), backup e replicação (16), Go com pgx e migrations (17) — e
agora está em forma de produção, com deploy e monitoramento (18).
A trilha do canal continua conectando: depois de Rust, Go, Docker e
PostgreSQL, o próximo curso é **"Entendendo IA: do Zero ao Seu
Primeiro Modelo"** — e o pgvector do episódio 14 já deixou a ponte
pronta. Estado final conferido e demo desfeita:

```sql
SELECT (SELECT count(*) FROM produtos)  AS produtos,   -- 7
       (SELECT count(*) FROM pedidos)   AS pedidos,    -- 9
       (SELECT count(*) FROM pedidos_historico)  AS hist,     -- 1000000
       (SELECT count(*) FROM clientes_historico) AS cli_hist; -- 50000
SELECT count(*) FROM tarefas;            -- 3
SELECT count(*) FROM schema_migrations;  -- 2
```

- Desafio final: suba esta stack num servidor seu (Coolify ou
  compose puro), cadastre a senha pela variável de ambiente, conclua
  a tarefa "Deploy no Coolify" pela API em produção e agende o
  backup da cena 8. Depois derrube o container do banco, restaure o
  dump num volume novo e confira as quatro contagens — é o curso
  inteiro em um exercício só.

## Prompt de foco (NotebookLM)
Mostre o código, o compose, o SQL e as saídas completas na tela em
pelo menos 70% dos slides: a migration 0003 adicionando a coluna
prazo date em tarefas e se registrando em schema_migrations, a
concluirTarefa com UPDATE parametrizado, RETURNING e ErrNoRows
virando 404, o compose de produção com o banco sem porta pública,
healthcheck pg_isready respondendo healthy e depends_on com
condition service_healthy, o Dockerfile multi-stage com binário
estático e usuário sem privilégio, o .env.example sem segredo, a API
no ar respondendo GET /healthz 200 com banco ok, a lista das três
tarefas Estudar pgx, Versionar migrations e Deploy no Coolify, o
POST concluindo a tarefa 3 e o id 999 retornando 404, o passo a
passo do deploy no Coolify com variáveis de ambiente, domínio só na
API e healthcheck, o monitoramento com pg_stat_activity, o banco de
237 MB e pedidos_historico ocupando 225 MB, o log real de query
lenta com duration 301.156 ms, o pg_stat_statements exigindo
shared_preload_libraries e CREATE EXTENSION, o pg_dump de 20 MB em
4,4 segundos com pg_restore -l conferindo e o cron de backup diário,
o checklist de produção completo e o encerramento recapitulando os
18 episódios com a ponte para o curso Entendendo IA e a loja intacta
em 7, 9, 1.000.000 e 50.000. Formato Explicativo, estilo Clássico,
revisar notas ligado.
