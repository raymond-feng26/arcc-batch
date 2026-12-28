package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"arcc-batch/task"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Experiment struct {
	Name       string         `json:"name"`
	Seeds      int            `json:"seeds"`
	Strategies map[string]any `json:"strategies"` // 策略名 → 红方的设置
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
	var added int64
	for seed := 1; seed <= exp.Seeds; seed++ {
		for strategy, red := range exp.Strategies {
			config, err := json.Marshal(map[string]any{"seed": seed, "red": red})
			if err != nil {
				http.Error(w, "json marshal error", http.StatusInternalServerError)
				return
			}
			tag, err := d.db.Exec(r.Context(), insertSQL, exp.Name, strategy, seed, string(config))
			if err != nil {
				log.Println("submit:", err)
				http.Error(w, "database error", http.StatusInternalServerError)
				return
			}
			added += tag.RowsAffected()
		}
	}
	fmt.Fprintf(w, "added %d tasks\n", added)
}

const insertSQL = `
INSERT INTO tasks (experiment, strategy, seed, config)
VALUES ($1, $2, $3, $4)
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
SET status = 'done', result = $2
WHERE id = $1 AND status <> 'done'`

const giveBackSQL = `UPDATE tasks
SET status =CASE WHEN tries >= 3 THEN 'failed' ELSE 'idle' END , result = $2
WHERE id = $1 AND status = 'running'`

const (
	idle    = "idle"
	running = "running"
	done    = "done"
	failed  = "failed"
)

const maxTries = 3

const lease = 30 * time.Second

type item struct {
	task     task.Task
	status   string
	result   task.Result
	deadline time.Time
	tries    int
}

type Dispatcher struct {
	mu    sync.Mutex
	items []item
	db    *pgxpool.Pool
}

func giveBack(it *item) {
	if it.tries >= maxTries {
		it.status = failed
		fmt.Printf("Task %d failed after %d tries with error: %s\n", it.task.ID, it.tries, it.result.Error)
		return
	}
	it.status = idle
	fmt.Printf("Task %d returned to idle for retry (try %d)\n", it.task.ID, it.tries)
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
	tag, err := d.db.Exec(r.Context(), sql, rep.ID, string(body))
	if err != nil {
		log.Println("report:", err)
		http.Error(w, "database error", http.StatusInternalServerError)
		return
	}
	fmt.Printf("Task %d reported with result: %+v, tag: %d\n", rep.ID, rep.Result, tag.RowsAffected())
}

func findIdle(state []item) int {
	for i, s := range state {
		if s.status == idle {
			return i
		}
	}
	return -1
}

func resetExpired(items []item) {
	now := time.Now()
	for i := range items {
		if items[i].status == running && now.After(items[i].deadline) {
			giveBack(&items[i])
		}
	}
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
	db, err := pgxpool.New(context.Background(), "postgres:///arcc?host=/var/run/postgresql")
	if err != nil {
		log.Fatal(err)
	}
	d := &Dispatcher{db: db}
	for i := 0; i < 5; i++ {
		t := task.Task{ID: i, Config: fmt.Sprintf(`{"seed":%d}`, i+1)}
		d.items = append(d.items, item{task: t, status: idle})
	}
	d.items = append(d.items, item{task: task.Task{ID: 5, Config: `{"seed":-1}`}, status: idle})
	http.HandleFunc("POST /claim", d.claim)
	http.HandleFunc("POST /report", d.report)
	http.HandleFunc("POST /experiments", d.submit)
	fmt.Println("listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}
