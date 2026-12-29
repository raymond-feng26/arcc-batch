package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"

	"arcc-batch/task"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Experiment struct {
	Name       string         `json:"name"`
	Seeds      int            `json:"seeds"`
	Strategies map[string]any `json:"strategies"` // strategy name to red team settings
}

type Row struct {
	Strategy string `json:"strategy"`
	Matches  int    `json:"matches"`
	Wins     int    `json:"wins"`
	Losses   int    `json:"losses"`
	Draws    int    `json:"draws"`
}

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func (d *Dispatcher) submit(w http.ResponseWriter, r *http.Request) {
	var exp Experiment
	if err := json.NewDecoder(r.Body).Decode(&exp); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if exp.Name == "" || exp.Seeds <= 0 || len(exp.Strategies) == 0 {
		http.Error(w, "invalid experiment", http.StatusBadRequest)
		return
	}
	var strategies, configs []string
	var seeds []int
	for seed := 1; seed <= exp.Seeds; seed++ {
		for strategy, red := range exp.Strategies {
			config, err := json.Marshal(map[string]any{"seed": seed, "red": red})
			if err != nil {
				http.Error(w, "json marshal error", http.StatusInternalServerError)
				return
			}
			strategies = append(strategies, strategy)
			seeds = append(seeds, seed)
			configs = append(configs, string(config))
		}
	}
	tag, err := d.db.Exec(r.Context(), insertSQL, exp.Name, strategies, seeds, configs)
	if err != nil {
		log.Println("submit:", err)
		http.Error(w, "database error", http.StatusInternalServerError)
		return
	}
	fmt.Fprintf(w, "%d tasks added\n", tag.RowsAffected())
}

const resultsSQL = `SELECT strategy,
       count(*) AS matches,
       count(*) FILTER (WHERE result->>'winner' = 'red')  AS wins,
       count(*) FILTER (WHERE result->>'winner' = 'blue') AS losses,
       count(*) FILTER (WHERE result->>'winner' = 'draw') AS draws
FROM tasks
WHERE experiment = $1 AND status = 'done'
GROUP BY strategy
ORDER BY strategy;`

const insertSQL = `
INSERT INTO tasks (experiment, strategy, seed, config)
SELECT $1, * FROM unnest($2::text[], $3::int[], $4::text[])
ON CONFLICT DO NOTHING`

const claimSQL = `
UPDATE tasks
SET status = 'running', tries = tries + 1, deadline = now() + interval '30 seconds'
WHERE id = (
  SELECT id FROM tasks
  WHERE status = 'idle'
  ORDER BY id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
RETURNING id, config`

const expireSQL = `
UPDATE tasks
SET status = CASE WHEN tries >= 3 THEN 'failed' ELSE 'idle' END
WHERE status = 'running' AND now() > deadline`

const doneSQL = `UPDATE tasks
SET status = 'done', result = $2, worker = $3, run_ms = $4, finished_at = now()
WHERE id = $1 AND status <> 'done'`

const giveBackSQL = `UPDATE tasks
SET status = CASE WHEN tries >= 3 THEN 'failed' ELSE 'idle' END, result = $2, worker = $3, run_ms = $4
WHERE id = $1 AND status = 'running'`

type Dispatcher struct {
	db *pgxpool.Pool
}

func (d *Dispatcher) results(w http.ResponseWriter, r *http.Request) {
	rows, err := d.db.Query(r.Context(), resultsSQL, r.PathValue("name"))
	if err != nil {
		http.Error(w, "database error", http.StatusInternalServerError)
		log.Println("results:", err)
		return
	}
	defer rows.Close()

	out := []Row{}
	for rows.Next() {
		var x Row
		if err := rows.Scan(&x.Strategy, &x.Matches, &x.Wins, &x.Losses, &x.Draws); err != nil {
			http.Error(w, "database error", http.StatusInternalServerError)
			log.Println("results:", err)
			return
		}
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "database error", http.StatusInternalServerError)
		log.Println("results:", err)
		return
	}
	json.NewEncoder(w).Encode(out)
}

func (d *Dispatcher) report(w http.ResponseWriter, r *http.Request) {
	var rep task.Report
	if err := json.NewDecoder(r.Body).Decode(&rep); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	body, err := json.Marshal(rep.Result)
	if err != nil {
		http.Error(w, "json marshal error", http.StatusInternalServerError)
		return
	}
	sql := doneSQL
	if rep.Result.Error != "" {
		sql = giveBackSQL
	}
	tag, err := d.db.Exec(r.Context(), sql, rep.ID, string(body), rep.Worker, rep.RunMs)
	if err != nil {
		log.Println("report:", err)
		http.Error(w, "database error", http.StatusInternalServerError)
		return
	}
	fmt.Printf("Task %d reported with result: %+v, tag: %d\n", rep.ID, rep.Result, tag.RowsAffected())
}

func (d *Dispatcher) claim(w http.ResponseWriter, r *http.Request) {
	var t task.Task
	if _, err := d.db.Exec(r.Context(), expireSQL); err != nil {
		log.Println("expire:", err)
	}
	err := d.db.QueryRow(r.Context(), claimSQL).Scan(&t.ID, &t.Config)
	if errors.Is(err, pgx.ErrNoRows) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		http.Error(w, "database error", http.StatusInternalServerError)
		log.Println("claim:", err)
		return
	}
	json.NewEncoder(w).Encode(t)
}

func main() {
	db, err := pgxpool.New(context.Background(), env("DATABASE_URL", "postgres:///arcc?host=/var/run/postgresql"))
	if err != nil {
		log.Fatal(err)
	}
	d := &Dispatcher{db: db}
	http.HandleFunc("POST /claim", d.claim)
	http.HandleFunc("POST /report", d.report)
	http.HandleFunc("GET /experiments/{name}", d.results)
	http.HandleFunc("POST /experiments", d.submit)
	port := env("PORT", "8080")
	fmt.Println("listening on :" + port)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}
