# Código — Episódio 16: Backup, restore e replicação

Testado no frank-note (PostgreSQL 19.0, stack `curso-postgresql-ep1`,
banco `loja`, 237 MB). Módulo 5, Produção. Backup que nunca foi
restaurado não é backup: é esperança. Neste episódio a loja é
dumpada em dois formatos, restaurada num banco descartável com
conferência de contagens, copiada fisicamente com `pg_basebackup`
e replicada ao vivo para um segundo container descartável — escrita
no primário aparecendo na réplica, lag zero, réplica somente
leitura. E a cena pedida sobre o Pgpool-II para balancear leitura
entre réplicas. Estado final: réplica e arquivos de teste removidos,
loja intacta (7 produtos / 9 pedidos / 1.000.000 em
`pedidos_historico` / 50.000 em `clientes_historico`), stack do
curso parada com volume preservado. Base do episódio 17
(PostgreSQL com Go: pgx e migrations).

## Cena 1 — Revisão do exercício do episódio 15
A `carla_app` no grupo `app_loja`, com a policy estendida para
`cliente_id = 3`, enxerga só os pedidos 8, 11 e 13, todos `pago` —
nada da Ana. E a policy `AS RESTRICTIVE` escondendo `pendente`
soma com AND: a Ana continua com 3, a Carla com 3, e o Bruno cai
de 3 para 2 (some o pedido 7, `pendente`). Permissiva soma com OR,
restritiva soma com AND — era a pegadinha da cena 9.

```sql
CREATE ROLE carla_app LOGIN IN ROLE app_loja;
-- policy pedidos_do_cliente estendida: ... WHEN 'carla_app' THEN 3
SET ROLE carla_app;
SELECT id, cliente_id, status FROM pedidos ORDER BY id;
-- 8 | 3 | pago   11 | 3 | pago   13 | 3 | pago
RESET ROLE;

CREATE POLICY esconde_pendentes ON pedidos AS RESTRICTIVE
  TO app_loja USING (status <> 'pendente');
-- ana: 3   bruno: 2 (10 pago, 14 enviado)   carla: 3
```

## Cena 2 — Backup lógico, físico, RPO, RTO — e réplica não é backup
Duas famílias. Backup **lógico** (`pg_dump`): SQL ou arquivo
custom com os dados, portável entre versões, restaura tabela ou
banco inteiro; não guarda o cluster todo nem permite voltar a um
instante exato. Backup **físico** (`pg_basebackup` + WAL): cópia
dos arquivos do cluster, base da replicação e do PITR (voltar no
tempo). As perguntas que dimensionam tudo: **RPO** — quantos dados
posso perder (minutos? um dia?) e **RTO** — em quanto tempo preciso
estar de volta. E o aviso que a demo prova na cena 7: réplica não
é backup. `DROP TABLE` no primário replica em segundos; quem salva
do erro humano e da corrupção é backup testado, fora da máquina
(regra 3-2-1: 3 cópias, 2 mídias, 1 fora do local).

## Cena 3 — pg_dump: texto puro vs formato custom
Mesma loja, dois dumps. Texto puro: 64 MB em 3,6 s, é um script
SQL que se restaura com `psql` e se lê no editor — mas sem
compressão, sem restore seletivo nem paralelo. Formato custom
(`-Fc`): 20 MB em 6,1 s, comprimido, e é o que o `pg_restore`
entende. Para rotina, custom. Detalhe: `pg_dump` de um banco não
leva roles nem tablespaces — isso é `pg_dumpall --globals-only`
(671 bytes aqui), sem o qual o restore num cluster novo quebra
nos donos dos objetos.

```bash
pg_dump -U postgres -d loja -f loja.sql        # 64 MB, 3,6 s
pg_dump -U postgres -d loja -Fc -f loja.dump   # 20 MB, 6,1 s
pg_dumpall -U postgres --globals-only -f globals.sql
ls -lh loja.sql loja.dump globals.sql
```

## Cena 4 — pg_restore: listar, restaurar e conferir
Antes de restaurar, `--list` mostra o conteúdo do arquivo: 72
entradas no TOC, formato CUSTOM, dump da versão 19.0 — dá para
restaurar só uma tabela (`-t produtos`) ou em paralelo (`-j 4`).
O teste de verdade: restaurar num banco descartável
`loja_restore`, em 18 s, e conferir as contagens — 7 produtos,
9 pedidos, 1.000.000 de histórico, 50.000 clientes históricos,
idêntico ao original. Só depois dessa conferência o backup conta
como backup. Em produção, esse restore de teste entra na rotina
(semanal, por exemplo), não só no dia do desastre.

```bash
pg_restore --list loja.dump | head
# ; Archive created at 2026-12-27 19:26:47 UTC
# ;     TOC Entries: 72
# ;     Format: CUSTOM

createdb -U postgres loja_restore
pg_restore -U postgres -d loja_restore --no-owner loja.dump  # 18 s
psql -U postgres -d loja_restore -Atc \
 "SELECT (SELECT count(*) FROM produtos),
         (SELECT count(*) FROM pedidos),
         (SELECT count(*) FROM pedidos_historico),
         (SELECT count(*) FROM clientes_historico);"
-- 7|9|1000000|50000
dropdb -U postgres loja_restore
```

## Cena 5 — WAL e PITR: voltar a um instante exato
Toda escrita passa antes pelo WAL (write-ahead log), em segmentos
de 16 MB. Backup físico + arquivamento contínuo dos segmentos =
PITR: restaurar a base e reaplicar WAL até o segundo antes do
`DELETE` sem `WHERE`. Na stack do curso, `wal_level = replica`
(já pronto para replicar) mas `archive_mode = off` — sem arquivo
de WAL, sem PITR. Ligar é configuração, não código: `archive_mode
= on`, `archive_command` copiando cada segmento para fora da
máquina, e no restore `restore_command` + `recovery_target_time`.
Conceito demonstrado, não aplicado na stack do curso — quem for
para produção testa o ciclo inteiro antes de precisar dele.

```sql
SHOW wal_level;       -- replica
SHOW archive_mode;    -- off  (sem arquivamento, sem PITR)
SHOW max_wal_senders; -- 10
SELECT pg_current_wal_lsn(),
       pg_walfile_name(pg_current_wal_lsn());
-- 0/5D70ECB8 | 00000001000000000000005D
```

```ini
# postgresql.conf do primário (produção, exemplo)
archive_mode = on
archive_command = 'test ! -f /backup/wal/%f && cp %p /backup/wal/%f'
# no restore:
restore_command = 'cp /backup/wal/%f %p'
recovery_target_time = '2026-12-27 14:30:00'
recovery_target_action = 'promote'
```

## Cena 6 — pg_basebackup: a cópia física do cluster
`pg_basebackup` copia o cluster inteiro pela rede, consistente,
sem parar o primário: 266 MB em ~2–4 s aqui. A flag `-R` já grava
o `standby.signal` e o `primary_conninfo` no
`postgresql.auto.conf` — é o que transforma a cópia em réplica
pronta para subir. `-X stream` traz o WAL gerado durante a cópia.
Na demo, a conexão foi loopback com `trust` dentro do container;
em produção, role dedicada com `REPLICATION LOGIN`, senha forte e
linha `host replication` no `pg_hba.conf` — nunca o superusuário
pela rede.

```bash
pg_basebackup -h 127.0.0.1 -p 5432 -U postgres \
  -D /replica -R -X stream -P
# waiting for checkpoint
# 266516/266516 kB (100%), 1/1 tablespace

ls /replica/standby.signal        # existe: sobe como standby
grep primary_conninfo /replica/postgresql.auto.conf
# primary_conninfo = 'user=postgres host=127.0.0.1 port=5432 ...'
```

## Cena 7 — Replicação streaming ao vivo
Subindo a cópia como segundo container (porta 5434), o log mostra
a sequência: `entering standby mode`, `consistent recovery state
reached`, `ready to accept read-only connections`, `started
streaming WAL from primary`. `pg_is_in_recovery()` responde `t`.
Escrita no primário — criar `replica_demo` e inserir "chegou na
replica" — aparece na réplica em seguida. No primário,
`pg_stat_replication` mostra o `walreceiver` em `streaming`,
`async`, lag de **0 bytes**. Tentar escrever na réplica:
`cannot execute INSERT in a read-only transaction`. E o
`DROP TABLE` no primário também replica — a prova da cena 2.

```bash
docker run -d --name ep16-replica-demo --network container:curso-postgresql-ep1-db-1 \
  -v /tmp/ep16-replica:/replica --user postgres \
  --entrypoint postgres postgres:19 -D /replica -c port=5434
# LOG: entering standby mode
# LOG: database system is ready to accept read-only connections
# LOG: started streaming WAL from primary on timeline 1
```

```sql
-- na réplica (porta 5434)
SELECT pg_is_in_recovery();          -- t
SELECT * FROM replica_demo;          -- 1 | chegou na replica
INSERT INTO replica_demo VALUES (2,'nao pode');
-- ERROR: cannot execute INSERT in a read-only transaction

-- no primário
SELECT application_name, state, sync_state,
       pg_wal_lsn_diff(pg_current_wal_lsn(), replay_lsn) AS lag_bytes
FROM pg_stat_replication;
-- walreceiver | streaming | async | 0
```

## Cena 8 — Failover, promoção e os tipos de replicação
Se o primário cai, a réplica é promovida (`pg_ctl promote` ou
`SELECT pg_promote();`): ela sai do recovery, abre uma timeline
nova e vira o primário. O antigo primário, ao voltar, não pode
simplesmente reassumir — ele divergiu; o caminho é `pg_rewind`
para realinhar ou um novo `pg_basebackup`. Promoção manual sem
orquestração é onde mora o split-brain (dois primários aceitando
escrita); ferramenta de failover automático existe justamente
para não decidir isso no susto. E o mapa rápido: replicação
**física/streaming** copia o cluster inteiro, byte a byte, réplica
somente leitura — é a deste episódio. **Lógica** (`CREATE
PUBLICATION`/`SUBSCRIPTION`) copia tabelas escolhidas, permite
versões diferentes e escrita dos dois lados, com outros cuidados.
Assíncrona (a demo) pode perder as últimas transações num crash do
primário; síncrona (`synchronous_standby_names`) troca latência de
escrita por garantia.

## Cena 9 — Pgpool-II: balancear leitura entre réplicas
Com réplica no ar, surge a pergunta: quem decide para onde vai
cada query? O **Pgpool-II** fica entre a aplicação e os
PostgreSQL como proxy: pool de conexões, balanceamento de carga e
failover automático. No desenho clássico, escrita vai para o
primário e `SELECT` é distribuído entre as réplicas, aliviando o
primário. O risco conhecido é ler dado velho: escreveu no
primário, leu da réplica atrasada, não achou. A versão **4.8.0**,
lançada em 23/12/2026, ataca exatamente isso: importa o parser
SQL do **PostgreSQL 19** (entende a sintaxe nova ao decidir o
roteamento) e **acompanha escritas recentes entre sessões para
controlar o balanceamento** — read-after-write sem mandar tudo
para o primário. Também passou a obter o atraso de replicação de
um comando externo. Fonte: anúncio oficial em
postgresql.org/about/news/pgpool-ii-480-released-3503. Sem
benchmark inventado: o ganho real depende da carga de leitura e
do lag das suas réplicas — meça com `pg_stat_replication` antes e
depois.

```text
aplicação ──> Pgpool-II ── escrita ──> primário
                      └── SELECT ───> réplica 1 / réplica 2
              (pool de conexões + failover automático)
```

## Cena 10 — Limpeza, exercício e ponte
A demo se desfaz: tabela `replica_demo` dropada (e o drop
replicado), container da réplica removido, diretório do base
backup apagado, dumps de teste removidos. Loja conferida intacta
e `pg_stat_replication` de volta a zero — nenhuma réplica
pendurada na stack do curso. Resumo de produção: `pg_dump -Fc`
agendado e fora da máquina, restore testado na rotina, WAL
arquivado se o RPO pede minutos, réplica para leitura e
disponibilidade — nunca como substituto do backup.

```sql
SELECT (SELECT count(*) FROM produtos)  AS produtos,   -- 7
       (SELECT count(*) FROM pedidos)   AS pedidos,    -- 9
       (SELECT count(*) FROM pedidos_historico)  AS hist,     -- 1000000
       (SELECT count(*) FROM clientes_historico) AS cli_hist; -- 50000
SELECT count(*) FROM pg_stat_replication;  -- 0
```

- Exercício: agende um `pg_dump -Fc` diário da loja (cron ou
  timer) guardando 7 dias, e restaure o dump mais recente num
  banco descartável conferindo as quatro contagens desta cena.
  Depois crie a role `replicador` com `REPLICATION LOGIN` e a
  linha `host replication` no `pg_hba.conf`, refazendo o
  `pg_basebackup` sem usar o superusuário.
- Ponte: "Banco protegido e replicado, falta a aplicação falar
  com ele direito: no Episódio 17, PostgreSQL com Go — pgx, pool
  de conexões, queries parametrizadas e migrations versionadas."

## Prompt de foco (NotebookLM)
Mostre o SQL, os comandos e as saídas completas na tela em pelo
menos 70% dos slides: a revisão com a carla_app vendo só os
pedidos 8, 11 e 13 e a policy RESTRICTIVE derrubando o Bruno de
3 para 2 pedidos, o pg_dump texto de 64 MB em 3,6 s contra o
custom de 20 MB em 6,1 s e o pg_dumpall --globals-only de 671
bytes, o pg_restore --list com 72 entradas no TOC, o restore em
loja_restore em 18 s conferindo 7, 9, 1.000.000 e 50.000, o
wal_level replica com archive_mode off e o LSN 0/5D70ECB8, o
pg_basebackup de 266 MB com -R gravando standby.signal e
primary_conninfo, o log da réplica com entering standby mode e
started streaming WAL, o pg_is_in_recovery verdadeiro, a linha
"chegou na replica" aparecendo na réplica, o pg_stat_replication
com walreceiver streaming async e lag 0, o INSERT na réplica
tomando cannot execute INSERT in a read-only transaction, o DROP
TABLE replicando como prova de que réplica não é backup, o
diagrama do Pgpool-II roteando escrita ao primário e SELECT às
réplicas com o parser do PostgreSQL 19 e o acompanhamento de
escritas recentes da versão 4.8.0, e a limpeza com a loja intacta
e pg_stat_replication zerado. Formato Explicativo, estilo
Clássico, revisar notas ligado.
