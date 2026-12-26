# Código — Episódio 15: Usuários, permissões e Row Level Security

Testado no frank-note (PostgreSQL 19.0, stack `curso-postgresql-ep1`,
banco `loja`). Abre o Módulo 5, Produção. Até aqui tudo rodou como
`postgres`, o superusuário — em produção isso é o primeiro erro:
aplicação conectando como dono do banco pode apagar tabela, ler
tudo e ignorar qualquer regra. Segurança no Postgres tem três
camadas: quem pode conectar (`pg_hba.conf`), o que cada role pode
fazer (GRANT/REVOKE) e quais linhas cada um enxerga (Row Level
Security). A demo usa a loja como está: 7 produtos, 3 clientes
(Ana, Bruno, Carla) e 9 pedidos. Estado final: demonstração
desfeita — policies removidas, RLS desligado, roles de exemplo
apagadas, loja intacta (7 produtos / 9 pedidos / 1.000.000 em
`pedidos_historico` / 50.000 em `clientes_historico`). Base do
episódio 16 (backup, restore e replicação). Senhas abaixo são de
exemplo para a aula; em produção, senha forte e fora do código.

## Cena 1 — Revisão do exercício do episódio 14
Vetor da pergunta "quero trabalhar de casa com conforto"
(escritório e conforto altos, jogos baixos): a cadeira lidera com
0,911 e o teclado ABNT2 vem em segundo, 0,888 — o mesmo que o
trigram tinha colocado na frente, agora pelo motivo certo. E
trocando `<=>` por `<->` na busca do setup gamer, a ordem muda:
o teclado mecânico (L2 0,973) passa o headset (1,032), porque a
distância euclidiana pune diferença de tamanho do vetor, não só
de direção. Embedding de texto pede cosseno.

```sql
-- pergunta "trabalhar de casa com conforto":
-- [jogos .05, escritorio .90, conforto .95, audio .10,
--  video .20, digitacao .50, tela .30, mobilidade .10]
-- 4 | Cadeira ergonômica | 0.911
-- 7 | Teclado ABNT2      | 0.888
-- 2 | Mouse sem fio      | 0.615

-- setup gamer com <-> (euclidiana) em vez de <=> (cosseno):
-- 1 | Teclado mecânico | 0.973   <- era o 2o no cosseno
-- 5 | Headset gamer    | 1.032   <- era o 1o
-- 3 | Monitor 27 pol   | 1.149
```

## Cena 2 — O problema: tudo como superusuário
`current_user` é `postgres` e `pg_roles` mostra uma única role
não-interna: superusuário, pode criar role, banco e ignorar RLS
(`rolbypassrls`). Quem tem essa conexão tem o banco inteiro —
inclusive `DROP TABLE`. A regra de produção é menor privilégio:
cada aplicação e cada pessoa com a sua role, só com o necessário.

```sql
SELECT current_user, session_user;
-- postgres | postgres

SELECT rolname, rolsuper, rolcanlogin, rolcreaterole,
       rolcreatedb, rolbypassrls
FROM pg_roles WHERE rolname NOT LIKE 'pg\_%' ORDER BY 1;
-- postgres | t | t | t | t | t
```

## Cena 3 — Roles: usuário e grupo são a mesma coisa
No Postgres não há "usuário" e "grupo" separados: tudo é role.
Role com `LOGIN` conecta; sem login, serve de grupo. O desenho da
loja: `app_loja` é o grupo da aplicação, `ana_app` e `bruno_app`
são logins que herdam dele (`IN ROLE`), e `relatorios` é grupo
só de leitura. Herdar permissão do grupo é o padrão
(`INHERIT`); `NOINHERIT` exigiria `SET ROLE` explícito.

```sql
CREATE ROLE app_loja  NOLOGIN;
CREATE ROLE ana_app   LOGIN PASSWORD 'ana123'   IN ROLE app_loja;
CREATE ROLE bruno_app LOGIN PASSWORD 'bruno123' IN ROLE app_loja;
CREATE ROLE relatorios NOLOGIN;
```

## Cena 4 — GRANT: o mínimo necessário
Conectar não basta: precisa `CONNECT` no banco, `USAGE` no schema
e privilégio em cada tabela. A aplicação lê produtos e mexe em
pedidos; relatórios só leem. Nada de `GRANT ALL`: quem só lê,
só recebe `SELECT`. A conferência é em
`information_schema.role_table_grants`.

```sql
GRANT CONNECT ON DATABASE loja TO app_loja, relatorios;
GRANT USAGE ON SCHEMA public TO app_loja, relatorios;
GRANT SELECT ON produtos TO app_loja;
GRANT SELECT, INSERT, UPDATE ON pedidos TO app_loja;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO app_loja;
GRANT SELECT ON clientes, pedidos, itens_pedido, produtos TO relatorios;

SELECT grantee, table_name, privilege_type
FROM information_schema.role_table_grants
WHERE grantee IN ('app_loja','relatorios') ORDER BY 1,2,3;
-- app_loja   | pedidos  | INSERT / SELECT / UPDATE
-- app_loja   | produtos | SELECT
-- relatorios | clientes, itens_pedido, pedidos, produtos | SELECT
```

## Cena 5 — Testando como a aplicação: permitido e negado
`SET ROLE` troca o usuário efetivo da sessão — é assim que se
testa permissão sem reconectar (`session_user` continua
`postgres`, `current_user` vira `ana_app`). Ler produtos e
pedidos funciona; alterar preço e ler clientes, não:
`permission denied`. Erro de permissão em produção quase sempre
é GRANT faltando — ou GRANT demais que ninguém percebeu.

```sql
SET ROLE ana_app;
SELECT current_user, session_user;  -- ana_app | postgres
SELECT count(*) FROM produtos;      -- 7
SELECT count(*) FROM pedidos;       -- 9 (ainda sem RLS: ve todos)
UPDATE produtos SET preco = preco WHERE id = 1;
-- ERROR: permission denied for table produtos
SELECT * FROM clientes LIMIT 1;
-- ERROR: permission denied for table clientes
RESET ROLE;
```

## Cena 6 — Privilégio por coluna e default privileges
Dá para liberar só parte da tabela: `SELECT (id, nome)` em
clientes deixa ver quem é quem, mas o e-mail continua negado.
E tabela nova nasce sem GRANT para ninguém além do dono — para
não esquecer a cada `CREATE TABLE`, `ALTER DEFAULT PRIVILEGES`
define o que objetos futuros já nascem concedendo. Atenção: vale
para objetos criados pela role que executou o comando.

```sql
GRANT SELECT (id, nome) ON clientes TO app_loja;
SET ROLE ana_app;
SELECT id, nome FROM clientes ORDER BY id;
-- 1 Ana Souza / 2 Bruno Lima / 3 Carla Mendes
SELECT email FROM clientes LIMIT 1;
-- ERROR: permission denied for table clientes
RESET ROLE;
REVOKE SELECT (id, nome) ON clientes FROM app_loja;

ALTER DEFAULT PRIVILEGES IN SCHEMA public
  GRANT SELECT ON TABLES TO relatorios;
CREATE TABLE promo_demo (id int);
SELECT has_table_privilege('relatorios','promo_demo','SELECT');
-- t
DROP TABLE promo_demo;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
  REVOKE SELECT ON TABLES FROM relatorios;
```

## Cena 7 — pg_hba.conf: quem pode conectar, e como
Antes do GRANT existe a porta: `pg_hba.conf` decide, por origem,
banco e usuário, qual autenticação vale. Na imagem Docker do
curso: local e loopback com `trust` (sem senha, só dentro do
container) e rede com `scram-sha-256`. Em produção: nada de
`trust` fora do loopback, nada de `0.0.0.0/0` sem pensar, e
`pg_hba_file_rules` mostra as regras sem abrir o arquivo.
Mudou o arquivo, `SELECT pg_reload_conf();` aplica sem reiniciar.

```sql
SHOW hba_file;
-- /var/lib/postgresql/19/docker/pg_hba.conf

SELECT type, database, user_name, address, auth_method
FROM pg_hba_file_rules;
-- local | {all} | {all} |           | trust
-- host  | {all} | {all} | 127.0.0.1 | trust
-- host  | {all} | {all} | ::1       | trust
-- host  | {all} | {all} | all       | scram-sha-256
```

## Cena 8 — Row Level Security: cada um só vê os seus pedidos
GRANT controla a tabela; RLS controla a linha. Ligando RLS em
`pedidos` e criando uma policy para o grupo `app_loja`, a Ana só
enxerga pedidos com `cliente_id = 1` e o Bruno só os dele — sem
mudar nenhuma query da aplicação. `USING` filtra o que se lê,
apaga e atualiza; `WITH CHECK` valida o que se grava: tentar
inserir pedido em nome do Bruno logado como Ana viola a policy.
Sem policy aplicável, o padrão é negar tudo (0 linhas), não
liberar. `pg_policies` lista o que está valendo.

```sql
ALTER TABLE pedidos ENABLE ROW LEVEL SECURITY;
CREATE POLICY pedidos_do_cliente ON pedidos TO app_loja
USING (cliente_id = CASE current_user
        WHEN 'ana_app' THEN 1 WHEN 'bruno_app' THEN 2 END)
WITH CHECK (cliente_id = CASE current_user
        WHEN 'ana_app' THEN 1 WHEN 'bruno_app' THEN 2 END);

SELECT policyname, roles, cmd FROM pg_policies
WHERE tablename = 'pedidos';
-- pedidos_do_cliente | {app_loja} | ALL

SET ROLE ana_app;
SELECT id, cliente_id, status FROM pedidos ORDER BY id;
-- 1 | 1 | enviado
-- 12 | 1 | pago
-- 15 | 1 | pago
INSERT INTO pedidos (cliente_id, status) VALUES (2,'pendente');
-- ERROR: new row violates row-level security policy
RESET ROLE;

SET ROLE bruno_app;
SELECT id, cliente_id, status FROM pedidos ORDER BY id;
-- 7 | 2 | pendente
-- 10 | 2 | pago
-- 14 | 2 | enviado
RESET ROLE;
```

## Cena 9 — As armadilhas: dono, FORCE e policies permissivas
Três pegadinhas reais. Primeira: o dono da tabela ignora RLS por
padrão — e superusuário ignora sempre, mesmo com FORCE. Numa
tabela demo do `dono_demo`, sem FORCE ele vê 3 linhas; com
`FORCE ROW LEVEL SECURITY`, vê 0, porque a única policy é para
outra role. Segunda: role sem policy aplicável vê 0 linhas —
foi o `relatorios` até ganhar policy própria com `USING (true)`.
Terceira: policies permissivas se somam com OR: uma policy
extra baseada em variável de sessão (`app.cliente_id`, o padrão
multi-tenant de aplicação com pool) fez a Ana ver os pedidos
dela E os da Carla. Policy nova não restringe a antiga; para
restringir, `AS RESTRICTIVE` (soma com AND).

```sql
-- tabela demo do dono_demo, policy so para app_demo (dono='ana')
SET ROLE app_demo;   SELECT * FROM demo_rls;        -- 2 linhas
RESET ROLE;
SET ROLE dono_demo;  SELECT count(*) FROM demo_rls; -- 3 (dono ignora)
RESET ROLE;
ALTER TABLE demo_rls FORCE ROW LEVEL SECURITY;
SET ROLE dono_demo;  SELECT count(*) FROM demo_rls; -- 0
RESET ROLE;
SELECT count(*) FROM demo_rls;                      -- 3 (superusuario)

-- padrao multi-tenant: variavel de sessao
CREATE POLICY pedidos_sessao ON pedidos TO app_loja
USING (cliente_id = nullif(current_setting('app.cliente_id', true),'')::int);
SET ROLE ana_app;
SET app.cliente_id = '3';
SELECT id, cliente_id FROM pedidos ORDER BY id;
-- 6 linhas: os 3 da Ana + os 3 da Carla (OR entre policies)
RESET ROLE;
```

## Cena 10 — Limpeza, exercício e ponte
A demo se desfaz na ordem inversa: policies fora, RLS desligado,
`DROP OWNED BY` limpa privilégios e objetos das roles de exemplo
e `DROP ROLE` apaga os logins. Loja conferida intacta. Em
produção, o desenho fica: aplicação nunca como superusuário,
grupo por função, GRANT mínimo, RLS onde há dado de cliente —
e teste de permissão com `SET ROLE` antes de subir.

```sql
DROP POLICY pedidos_sessao ON pedidos;
DROP POLICY pedidos_do_cliente ON pedidos;
ALTER TABLE pedidos DISABLE ROW LEVEL SECURITY;
DROP OWNED BY app_loja, ana_app, bruno_app, relatorios;
DROP ROLE ana_app, bruno_app, relatorios, app_loja;

SELECT (SELECT count(*) FROM produtos)  AS produtos,   -- 7
       (SELECT count(*) FROM pedidos)   AS pedidos,    -- 9
       (SELECT count(*) FROM pedidos_historico)  AS hist,     -- 1000000
       (SELECT count(*) FROM clientes_historico) AS cli_hist; -- 50000
```

- Exercício: crie a role `carla_app` no grupo `app_loja`, estenda
  a policy para ela ver só os pedidos do `cliente_id = 3` e prove
  com `SET ROLE` que ela não enxerga os da Ana. Depois crie uma
  policy `AS RESTRICTIVE` que esconda pedidos com status
  `pendente` de todo o grupo e confira o efeito nos três logins.
- Ponte: "Segurança pronta, o próximo passo de produção é não
  perder dado: backup, restore e replicação no Episódio 16 —
  inclusive apagar o banco e restaurar do zero."

## Prompt de foco (NotebookLM)
Mostre o SQL e as saídas completas na tela em pelo menos 70% dos
slides: a revisão com a cadeira em 0,911 e o teclado ABNT2 em
0,888 na pergunta de conforto e a troca de <=> por <-> invertendo
headset e teclado mecânico, o current_user postgres com
rolbypassrls ligado, as roles app_loja, ana_app, bruno_app e
relatorios criadas com IN ROLE, os GRANT mínimos e a conferência
em role_table_grants, o SET ROLE ana_app lendo 7 produtos e 9
pedidos e tomando permission denied em UPDATE de produtos e
SELECT em clientes, o privilégio por coluna liberando id e nome
mas negando email, o ALTER DEFAULT PRIVILEGES fazendo a tabela
nova nascer legível para relatorios, o pg_hba_file_rules com
trust local e scram-sha-256 na rede, a policy pedidos_do_cliente
fazendo a Ana ver só os pedidos 1, 12 e 15 e o Bruno só 7, 10 e
14, o INSERT em nome de outro violando a policy, o dono vendo 3
linhas sem FORCE e 0 com FORCE enquanto o superusuário segue
vendo 3, a policy de sessão somando com OR e mostrando 6 linhas,
e a limpeza com DROP OWNED BY deixando a loja intacta.
Formato Explicativo, estilo Clássico, revisar notas ligado.
