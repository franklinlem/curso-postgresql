// Episódio 17 — PostgreSQL com Go: pgx e migrations.
// A loja dos episódios anteriores, agora acessada por código Go:
// pool de conexões, queries parametrizadas, transação, scan de
// tipos (numeric, jsonb, timestamptz), erro tratado pelo código
// SQLSTATE e migrations versionadas criando a tabela tarefas —
// a API de tarefas do curso de Go saindo da memória para o banco.
//
// Uso:
//
//	DATABASE_URL='postgres://postgres:senha@localhost:5433/loja?sslmode=disable' go run .
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.up.sql
var migrationsFS embed.FS

func main() {
	ctx := context.Background()
	pool := conectar(ctx)
	defer pool.Close()

	buscaParametrizada(ctx, pool)
	scanDeTipos(ctx, pool)
	insertEErroTratado(ctx, pool)
	transacao(ctx, pool)
	poolSobConcorrencia(ctx, pool)
	migrations(ctx, pool)
	contextoComTimeout(ctx, pool)
}

// Cena: pool de conexões. Uma conexão por requisição é caro
// (handshake + autenticação); o pool reaproveita e limita.
func conectar(ctx context.Context) *pgxpool.Pool {
	url := os.Getenv("DATABASE_URL") // senha fora do código
	if url == "" {
		log.Fatal("defina DATABASE_URL")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		log.Fatal(err)
	}
	cfg.MaxConns = 5
	cfg.MinConns = 1
	cfg.MaxConnLifetime = 30 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	if err := pool.Ping(ctx); err != nil {
		log.Fatal(err)
	}
	var versao string
	err = pool.QueryRow(ctx,
		"SELECT current_setting('server_version')").Scan(&versao)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("conectado: PostgreSQL %s, pool MaxConns=%d\n",
		versao, cfg.MaxConns)
	return pool
}

// Cena: query parametrizada. O valor vai separado do SQL ($1),
// então texto do usuário nunca vira comando: anti SQL injection.
func buscaParametrizada(ctx context.Context, pool *pgxpool.Pool) {
	for _, termo := range []string{
		"Teclado mecânico",
		"' OR 1=1 --", // tentativa clássica de injection
	} {
		var nome string
		var preco pgtype.Numeric
		err := pool.QueryRow(ctx,
			"SELECT nome, preco FROM produtos WHERE nome = $1",
			termo).Scan(&nome, &preco)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			fmt.Printf("busca %q: nenhum produto\n", termo)
		case err != nil:
			log.Fatal(err)
		default:
			f, _ := preco.Float64Value()
			fmt.Printf("busca %q: %s, R$ %.2f\n", termo, nome, f.Float64)
		}
	}
}

// Cena: scan de tipos. numeric não é float (dinheiro não se
// guarda em float), jsonb vira map, timestamptz vira time.Time.
func scanDeTipos(ctx context.Context, pool *pgxpool.Pool) {
	rows, err := pool.Query(ctx, `
		SELECT id, nome, preco, atributos, atualizado_em
		FROM produtos ORDER BY id LIMIT 3`)
	if err != nil {
		log.Fatal(err)
	}
	defer rows.Close() // esquecer o Close segura a conexão do pool

	for rows.Next() {
		var id int64
		var nome string
		var preco pgtype.Numeric
		var atributosJSON []byte
		var atualizadoEm time.Time
		if err := rows.Scan(&id, &nome, &preco,
			&atributosJSON, &atualizadoEm); err != nil {
			log.Fatal(err)
		}
		var atributos map[string]any
		if err := json.Unmarshal(atributosJSON, &atributos); err != nil {
			log.Fatal(err)
		}
		f, _ := preco.Float64Value()
		fmt.Printf("#%d %s R$ %.2f marca=%v atualizado=%s\n",
			id, nome, f.Float64, atributos["marca"],
			atualizadoEm.Format("2006-01-02"))
	}
	if err := rows.Err(); err != nil {
		log.Fatal(err)
	}
}

// Cena: INSERT ... RETURNING e erro tratado pelo SQLSTATE.
// 23505 = unique_violation: e-mail repetido não derruba a API.
func insertEErroTratado(ctx context.Context, pool *pgxpool.Pool) {
	var id int64
	err := pool.QueryRow(ctx, `
		INSERT INTO clientes (nome, email)
		VALUES ($1, $2) RETURNING id`,
		"Duda Teste", "duda@exemplo.com").Scan(&id)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("cliente inserido: id=%d\n", id)
	defer pool.Exec(ctx, "DELETE FROM clientes WHERE id = $1", id)

	_, err = pool.Exec(ctx, `
		INSERT INTO clientes (nome, email) VALUES ($1, $2)`,
		"Outra Duda", "duda@exemplo.com")
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		fmt.Printf("duplicado tratado: SQLSTATE %s (%s)\n",
			pgErr.Code, pgErr.ConstraintName)
	} else {
		log.Fatalf("esperava unique_violation, veio: %v", err)
	}
}

// Cena: transação no código. Pedido + item + baixa de estoque
// ou tudo, ou nada. A segunda tentativa pede 999 mouses e o
// rollback desfaz o pedido inteiro.
func transacao(ctx context.Context, pool *pgxpool.Pool) {
	pedidoID := criarPedido(ctx, pool, 1, 2, 2) // Ana, 2 mouses
	fmt.Printf("pedido %d criado, estoque do mouse baixou\n", pedidoID)
	// limpeza da demo: apaga o pedido (cascade nos itens) e
	// devolve o estoque, para a loja ficar como estava
	defer func() {
		pool.Exec(ctx, "DELETE FROM pedidos WHERE id = $1", pedidoID)
		pool.Exec(ctx,
			"UPDATE produtos SET estoque = estoque + 2 WHERE id = 2")
	}()

	_, err := tentarPedido(ctx, pool, 1, 2, 999)
	fmt.Printf("pedido de 999 mouses recusado: %v\n", err)

	var pedidos int
	pool.QueryRow(ctx, "SELECT count(*) FROM pedidos").Scan(&pedidos)
	fmt.Printf("pedidos após o rollback: %d "+
		"(9 originais + 1 da demo, apagado na limpeza)\n", pedidos)
}

func criarPedido(ctx context.Context, pool *pgxpool.Pool,
	clienteID, produtoID int64, qtd int) int64 {
	id, err := tentarPedido(ctx, pool, clienteID, produtoID, qtd)
	if err != nil {
		log.Fatal(err)
	}
	return id
}

func tentarPedido(ctx context.Context, pool *pgxpool.Pool,
	clienteID, produtoID int64, qtd int) (int64, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) // no-op depois do Commit

	var preco pgtype.Numeric
	var estoque int
	err = tx.QueryRow(ctx, `
		SELECT preco, estoque FROM produtos
		WHERE id = $1 FOR UPDATE`, produtoID).Scan(&preco, &estoque)
	if err != nil {
		return 0, err
	}
	if estoque < qtd {
		return 0, fmt.Errorf("estoque insuficiente: %d < %d",
			estoque, qtd)
	}

	var pedidoID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO pedidos (cliente_id) VALUES ($1)
		RETURNING id`, clienteID).Scan(&pedidoID)
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO itens_pedido
			(pedido_id, produto_id, quantidade, preco_unitario)
		VALUES ($1, $2, $3, $4)`,
		pedidoID, produtoID, qtd, preco)
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `
		UPDATE produtos SET estoque = estoque - $2 WHERE id = $1`,
		produtoID, qtd)
	if err != nil {
		return 0, err
	}
	return pedidoID, tx.Commit(ctx)
}

// Cena: pool sob concorrência. 50 goroutines, 5 conexões:
// ninguém abre conexão nova por query, a fila é do pool.
func poolSobConcorrencia(ctx context.Context, pool *pgxpool.Pool) {
	inicio := time.Now()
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
	fmt.Printf("50 counts de 1M de linhas em %s; pool: %d conexões, "+
		"%d aquisições\n", time.Since(inicio).Round(time.Millisecond),
		stat.TotalConns(), stat.AcquireCount())
}

// Cena: migrations versionadas. Cada arquivo .up.sql roda uma
// única vez, dentro de transação, registrado em
// schema_migrations. Rodar de novo não reaplica nada.
func migrations(ctx context.Context, pool *pgxpool.Pool) {
	_, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			versao text PRIMARY KEY,
			aplicada_em timestamptz NOT NULL DEFAULT now()
		)`)
	if err != nil {
		log.Fatal(err)
	}

	entradas, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		log.Fatal(err)
	}
	var arquivos []string
	for _, e := range entradas {
		arquivos = append(arquivos, e.Name())
	}
	sort.Strings(arquivos)

	for _, arquivo := range arquivos {
		versao := strings.TrimSuffix(arquivo, ".up.sql")
		var aplicada bool
		err := pool.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM schema_migrations
			WHERE versao = $1)`, versao).Scan(&aplicada)
		if err != nil {
			log.Fatal(err)
		}
		if aplicada {
			fmt.Printf("migration %s: já aplicada, pulando\n", versao)
			continue
		}
		sqlBytes, err := migrationsFS.ReadFile("migrations/" + arquivo)
		if err != nil {
			log.Fatal(err)
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			log.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			tx.Rollback(ctx)
			log.Fatal(err)
		}
		if _, err := tx.Exec(ctx,
			"INSERT INTO schema_migrations (versao) VALUES ($1)",
			versao); err != nil {
			tx.Rollback(ctx)
			log.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("migration %s: aplicada\n", versao)
	}

	// a API de tarefas do curso de Go, agora persistente
	var total int
	pool.QueryRow(ctx, "SELECT count(*) FROM tarefas").Scan(&total)
	if total == 0 {
		for _, t := range []struct {
			titulo     string
			prioridade int
		}{
			{"Estudar pgx", 3},
			{"Versionar migrations", 2},
			{"Deploy no Coolify", 1},
		} {
			pool.Exec(ctx, `
				INSERT INTO tarefas (titulo, prioridade)
				VALUES ($1, $2)`, t.titulo, t.prioridade)
		}
		pool.Exec(ctx, `
			UPDATE tarefas SET concluida = true
			WHERE titulo = 'Estudar pgx'`)
	}

	rows, err := pool.Query(ctx, `
		SELECT id, titulo, prioridade FROM tarefas
		WHERE NOT concluida ORDER BY prioridade DESC, criado_em`)
	if err != nil {
		log.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var titulo string
		var prioridade int
		rows.Scan(&id, &titulo, &prioridade)
		fmt.Printf("tarefa pendente #%d [P%d] %s\n",
			id, prioridade, titulo)
	}
}

// Cena: context com timeout. Query lenta não segura a conexão
// (nem o usuário) para sempre: o cancelamento chega ao banco.
func contextoComTimeout(ctx context.Context, pool *pgxpool.Pool) {
	ctxTimeout, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	inicio := time.Now()
	_, err := pool.Exec(ctxTimeout, "SELECT pg_sleep(2)")
	fmt.Printf("pg_sleep(2) com timeout de 200ms: erro em %s (%v)\n",
		time.Since(inicio).Round(time.Millisecond),
		errors.Is(err, context.DeadlineExceeded))
}
