package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"arcc-batch/task"
)

const (
	idle    = "idle"
	running = "running"
	done    = "done"
)

const lease = 30 * time.Second

type item struct {
	task     task.Task
	status   string
	result   task.Result
	deadline time.Time
}

type Dispatcher struct {
	mu    sync.Mutex
	items []item
}

func (d *Dispatcher) report(w http.ResponseWriter, r *http.Request) {
	var rep task.Report
	if err := json.NewDecoder(r.Body).Decode(&rep); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if rep.ID < 0 || rep.ID >= len(d.items) {
		http.Error(w, "no such task", http.StatusBadRequest)
		return
	}
	if d.items[rep.ID].status == done {
		return
	}
	d.items[rep.ID].status = done
	d.items[rep.ID].result = rep.Result
	fmt.Printf("Task %d completed with result: %+v\n", rep.ID, rep.Result)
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
			items[i].status = idle
			fmt.Printf("Task %d expired and reset to idle\n", items[i].task.ID)
		}
	}
}

func (d *Dispatcher) claim(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	resetExpired(d.items)
	if i := findIdle(d.items); i != -1 {
		d.items[i].status = running
		d.items[i].deadline = time.Now().Add(lease)
		json.NewEncoder(w).Encode(d.items[i].task)
		return
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}

func main() {
	d := &Dispatcher{}
	for i := 0; i < 5; i++ {
		t := task.Task{ID: i, Config: fmt.Sprintf(`{"seed":%d}`, i+1)}
		d.items = append(d.items, item{task: t, status: idle})
	}
	http.HandleFunc("POST /claim", d.claim)
	http.HandleFunc("POST /report", d.report)
	fmt.Println("listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}
