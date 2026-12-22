# Código — Episódio 6: Funções de data, texto e agregações avançadas

Testado no frank-note (PostgreSQL 19.0, banco `loja` no estado final do episódio 5:
receita de dezembro 3760.22 em 4 pedidos pagos/enviados, produtos com `categoria`).
A Cena 2 semeia outubro e novembro — rode uma única vez. Estado final: 7 pedidos
pagos/enviados com itens (out 509.70, nov 2098.90, dez 3760.22), base do episódio 7.

## Cena 1 — Revisão do exercício do episódio 5
Ranking de clientes com % da receita e o produto mais barato de cada categoria.

```sql
WITH total_por_cliente AS (
  SELECT c.nome, sum(i.quantidade * i.preco_unitario) AS total
  FROM clientes c
  JOIN pedidos p ON p.cliente_id = c.id
  JOIN itens_pedido i ON i.pedido_id = p.id
  WHERE p.status IN ('pago', 'enviado')
  GROUP BY c.nome
)
SELECT nome, total,
       rank() OVER (ORDER BY total DESC) AS ranking,
       round(100 * total / sum(total) OVER (), 1) AS pct_receita
FROM total_por_cliente
ORDER BY total DESC;
-- Carla Mendes | 2098.90 | 1 | 55.8
-- Ana Souza    |  951.52 | 2 | 25.3
-- Bruno Lima   |  709.80 | 3 | 18.9

WITH ranking AS (
  SELECT categoria, nome, preco,
         row_number() OVER (PARTITION BY categoria ORDER BY preco) AS rn
  FROM produtos
)
SELECT categoria, nome, preco FROM ranking WHERE rn = 1 ORDER BY categoria;
-- móveis | Cadeira ergonômica | 899.90
-- periféricos | Mouse sem fio | 129.90
-- vídeo | Monitor 27 pol | 1199.00
```

## Cena 2 — Semeando outubro e novembro
Relatório mensal com um mês só não mostra nada. Três pedidos retroativos,
mesmo padrão CTE + INSERT ... RETURNING do episódio 5.

```sql
WITH novo AS (
  INSERT INTO pedidos (cliente_id, status, criado_em)
  VALUES (3, 'pago', '2026-10-15 10:00-03') RETURNING id
)
INSERT INTO itens_pedido
SELECT id, 2, 2, 129.90 FROM novo          -- 2x Mouse sem fio
UNION ALL
SELECT id, 6, 1, 249.90 FROM novo;         -- Webcam HD
-- Carla em outubro: 509.70

WITH novo AS (
  INSERT INTO pedidos (cliente_id, status, criado_em)
  VALUES (2, 'enviado', '2026-11-08 10:00-03') RETURNING id
)
INSERT INTO itens_pedido SELECT id, 3, 1, 1199.00 FROM novo;  -- Monitor
-- Bruno em novembro: 1199.00

WITH novo AS (
  INSERT INTO pedidos (cliente_id, status, criado_em)
  VALUES (1, 'pago', '2026-11-22 10:00-03') RETURNING id
)
INSERT INTO itens_pedido SELECT id, 4, 1, 899.90 FROM novo;   -- Cadeira
-- Ana em novembro: 899.90
```

## Cena 3 — date_trunc: o relatório mensal
`date_trunc('month', criado_em)` corta a data para o dia 1 do mês — é a chave
do GROUP BY mensal. Com LAG (episódio 5), sai a variação mês a mês.

```sql
WITH mensal AS (
  SELECT date_trunc('month', p.criado_em)::date AS mes,
         count(DISTINCT p.id) AS pedidos,
         sum(i.quantidade * i.preco_unitario) AS receita
  FROM pedidos p
  JOIN itens_pedido i ON i.pedido_id = p.id
  WHERE p.status IN ('pago', 'enviado')
  GROUP BY 1
)
SELECT mes, pedidos, receita,
       lag(receita) OVER (ORDER BY mes) AS mes_anterior,
       round(100 * (receita - lag(receita) OVER (ORDER BY mes))
                 / lag(receita) OVER (ORDER BY mes), 1) AS variacao_pct
FROM mensal
ORDER BY mes;
-- 2026-10-01 | 1 |  509.70 | (NULL)  | (NULL)
-- 2026-11-01 | 2 | 2098.90 |  509.70 | 311.8
-- 2026-12-01 | 4 | 3760.22 | 2098.90 |  79.2
```
Armadilha: `count(*)` contaria itens, não pedidos — por isso `count(DISTINCT p.id)`.
`date_trunc` devolve timestamp; o `::date` limpa a hora do relatório.

## Cena 4 — extract: pedaços da data
`extract(campo FROM data)` tira ano, mês, dia da semana (0 = domingo) etc.

```sql
SELECT extract(year FROM criado_em) AS ano,
       extract(month FROM criado_em) AS mes,
       extract(dow FROM criado_em) AS dia_semana,
       count(*) AS pedidos
FROM pedidos
GROUP BY 1, 2, 3
ORDER BY 1, 2, 3;
-- 2026 | 10 | 4 | 1   (quinta)
-- 2026 | 11 | 0 | 2   (domingos)
-- 2026 | 12 | 0 | 3
-- 2026 | 12 | 1 | 1   (segunda)
-- 2026 | 12 | 6 | 2   (sábados)
```

## Cena 5 — interval: contas com datas
Somar e subtrair tempo é aritmética: `data - interval '30 days'`. No código
real, a âncora é `CURRENT_DATE`; aqui a data é fixa para o resultado repetir.

```sql
SELECT p.id, c.nome, p.criado_em::date AS data,
       date '2026-12-22' - p.criado_em::date AS dias_atras
FROM pedidos p
JOIN clientes c ON c.id = p.cliente_id
WHERE p.criado_em >= date '2026-12-22' - interval '30 days'
ORDER BY p.criado_em;
-- 7 pedidos nos últimos 30 dias (o mais antigo: Ana, 2026-11-22, 30 dias atrás)

SELECT date '2026-12-22' + interval '7 days' AS daqui_7_dias,
       age(date '2026-12-22', date '2026-10-15') AS idade_primeira_venda;
-- 2026-12-29 | 2 mons 7 days
```

## Cena 6 — to_char: formatar para exibir (e a armadilha do locale)
`to_char` formata data e número com máscara. Mas separador decimal e moeda
seguem o locale do servidor — neste container, en_US: sai `3,760.22`, não
`3.760,22`, e `SET lc_numeric = 'pt_BR.utf8'` dá erro porque o locale nem
está instalado. Regra prática: banco devolve `numeric`, quem formata moeda
é a aplicação.

```sql
SELECT to_char(date '2026-12-22', 'DD/MM/YYYY') AS data_br,
       to_char(3760.22, 'FM999G999D00') AS valor;
-- 22/12/2026 | 3,760.22   (locale en_US do container)
```

## Cena 7 — string_agg e array_agg: juntar as linhas num texto só
Agregação que concatena: os produtos de cada pedido numa linha, na ordem que
você mandar (ORDER BY dentro do agregado).

```sql
SELECT p.id,
       string_agg(pr.nome, ', ' ORDER BY pr.nome) AS produtos,
       array_agg(pr.id ORDER BY pr.nome) AS ids
FROM pedidos p
JOIN itens_pedido i ON i.pedido_id = p.id
JOIN produtos pr ON pr.id = i.produto_id
GROUP BY p.id
ORDER BY p.id;
-- 1  | Mouse sem fio, Teclado mecânico    | {2,1}
-- 10 | Headset gamer, Webcam HD           | {5,6}
-- 11 | Cadeira ergonômica, Monitor 27 pol | {4,3}
-- 13 | Mouse sem fio, Webcam HD           | {2,6}
-- (7 pedidos com itens)

SELECT categoria,
       string_agg(nome, ' | ' ORDER BY preco DESC) AS produtos
FROM produtos
GROUP BY categoria
ORDER BY categoria;
-- periféricos | Headset gamer | Teclado mecânico | Webcam HD | Teclado ABNT2 | Mouse sem fio
```
Sem o ORDER BY dentro do `string_agg`, a ordem dos nomes é a que o banco quiser.

## Cena 8 — FILTER: agregação condicional sem CASE
`count(*) FILTER (WHERE ...)` conta só as linhas que passam no filtro —
vários recortes na mesma passada, sem subconsulta.

```sql
SELECT count(*) AS pedidos,
       count(*) FILTER (WHERE status = 'pago') AS pagos,
       count(*) FILTER (WHERE status = 'enviado') AS enviados,
       count(*) FILTER (WHERE status = 'pendente') AS pendentes
FROM pedidos;
-- 9 | 6 | 2 | 1

SELECT c.nome,
       count(DISTINCT p.id) FILTER (WHERE p.status IN ('pago', 'enviado')) AS pedidos_validos,
       coalesce(sum(i.quantidade * i.preco_unitario)
                FILTER (WHERE p.status IN ('pago', 'enviado')), 0) AS receita
FROM clientes c
LEFT JOIN pedidos p ON p.cliente_id = c.id
LEFT JOIN itens_pedido i ON i.pedido_id = p.id
GROUP BY c.nome
ORDER BY receita DESC;
-- Carla Mendes | 3 | 2608.60
-- Bruno Lima   | 2 | 1908.80
-- Ana Souza    | 3 | 1851.42
```

## Cena 9 — Funções de texto do dia a dia
```sql
SELECT nome, upper(nome) AS maiusculas, length(nome) AS tamanho,
       split_part(email, '@', 1) AS usuario,
       split_part(email, '@', 2) AS dominio
FROM clientes
ORDER BY id;
-- Ana Souza | ANA SOUZA | 9 | ana | exemplo.com

SELECT concat(nome, ' <', email, '>') AS contato,
       left(nome, 3) AS iniciais,
       replace(email, 'exemplo.com', 'loja.com.br') AS email_novo
FROM clientes
ORDER BY id;
-- Ana Souza <ana@exemplo.com> | Ana | ana@loja.com.br

SELECT nome FROM produtos
WHERE lower(nome) LIKE '%teclado%'
ORDER BY nome;
-- Teclado ABNT2 | Teclado mecânico
```
`lower(nome) LIKE` é o primo manual do ILIKE do episódio 3 — útil quando o
termo de busca já vem normalizado da aplicação.

## Cena 10 — Exercício e ponte
- Exercício: receita por categoria com string_agg dos produtos vendidos e
  FILTER separando pago x enviado; e os pedidos do mês atual com date_trunc
  comparado a CURRENT_DATE.
- Ponte: "Relatório mensal pronto. No Episódio 7, views, funções e triggers:
  salvar esse relatório como VIEW e auditar alterações automaticamente com
  PL/pgSQL."

## Prompt de foco (NotebookLM)
Mostre o SQL completo na tela em pelo menos 70% dos slides: a revisão do
exercício, a semeadura de outubro/novembro, o relatório mensal com date_trunc
e variação com LAG, extract, interval de 30 dias, to_char com a armadilha do
locale en_US, string_agg/array_agg, FILTER por status e as funções de texto.
Use os números reais da loja (out 509.70, nov 2098.90, dez 3760.22). Formato
Explicativo, estilo Clássico, revisar notas ligado.
