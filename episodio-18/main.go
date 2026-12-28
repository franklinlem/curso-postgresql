package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var pool *pgxpool.Pool

func healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		http.Error(w, `{"status":"erro","banco":"inacessivel"}`, http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok", "banco": "ok"})
}

type Tarefa struct {
	ID         int64  `json:"id"`
	Titulo     string `json:"titulo"`
	Concluida  bool   `json:"concluida"`
	Prioridade int    `json:"prioridade"`
}

func listarTarefas(w http.ResponseWriter, r *http.Request) {
	rows, err := pool.Query(r.Context(),
		`SELECT id, titulo, concluida, prioridade FROM tarefas ORDER BY id`)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	tarefas := []Tarefa{}
	for rows.Next() {
		var t Tarefa
		if err := rows.Scan(&t.ID, &t.Titulo, &t.Concluida, &t.Prioridade); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		tarefas = append(tarefas, t)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(tarefas)
}

func concluirTarefa(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "id invalido", http.StatusBadRequest)
		return
	}
	var t Tarefa
	err = pool.QueryRow(r.Context(), `
		UPDATE tarefas SET concluida = true WHERE id = $1
		RETURNING id, titulo, concluida, prioridade`, id).
		Scan(&t.ID, &t.Titulo, &t.Concluida, &t.Prioridade)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, `{"erro":"tarefa nao encontrada"}`, http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(t)
}

func main() {
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	cfg.MaxConns = 5
	pool, err = pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("GET /tarefas", listarTarefas)
	mux.HandleFunc("POST /tarefas/{id}/concluir", concluirTarefa)
	porta := os.Getenv("PORT")
	if porta == "" {
		porta = "8080"
	}
	log.Printf("api de tarefas ouvindo na porta %s", porta)
	log.Fatal(http.ListenAndServe(":"+porta, mux))
}
