package main

import (
	"arcc-batch/task"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// newTest gives each test a dispatcher with an empty tasks table.
// It uses its own database, because it deletes everything in it.
func newTest(t *testing.T) *Dispatcher {
	t.Helper()
	url := env("TEST_DATABASE_URL", "postgres:///arcc_test?host=/var/run/postgresql")
	db, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	schema, err := os.ReadFile("../schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(context.Background(), string(schema)); err != nil {
		t.Fatal(err)
	}
	return &Dispatcher{db: db}
}

// call sends a request to a handler and returns the status code and body.
func call(h http.HandlerFunc, body string) (int, string) {
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
	return w.Code, w.Body.String()
}

// addTasks submits an experiment with n matches.
func addTasks(t *testing.T, d *Dispatcher, n int) {
	t.Helper()
	code, body := call(d.submit, fmt.Sprintf(`{"name":"test","seeds":%d,"strategies":{"a":{}}}`, n))
	if code != http.StatusOK {
		t.Fatalf("submit: %d %s", code, body)
	}
}

func TestExpiredTaskIsHandedOutAgain(t *testing.T) {
	d := newTest(t)
	addTasks(t, d, 1)

	if code, _ := call(d.claim, ""); code != http.StatusOK {
		t.Fatalf("first claim: got %d, want 200", code)
	}
	if code, _ := call(d.claim, ""); code != http.StatusNoContent {
		t.Fatalf("claim while running: got %d, want 204", code)
	}

	// pretend 30 seconds have passed
	if _, err := d.db.Exec(context.Background(), "UPDATE tasks SET deadline = now() - interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	if code, _ := call(d.claim, ""); code != http.StatusOK {
		t.Fatalf("claim after the deadline: got %d, want 200", code)
	}
}

func TestSecondReportIsIgnored(t *testing.T) {
	d := newTest(t)
	addTasks(t, d, 1)
	if code, _ := call(d.claim, ""); code != http.StatusOK {
		t.Fatalf("claim: got %d, want 200", code)
	}
	if code, _ := call(d.report, `{"id":1,"result":{"winner":"red"}}`); code != http.StatusOK {
		t.Fatalf("first report: got %d, want 200", code)
	}
	if code, _ := call(d.report, `{"id":1,"result":{"winner":"blue"}}`); code != http.StatusOK {
		t.Fatalf("report submit blue: got %d, want 200", code)
	}
	var winner string
	err := d.db.QueryRow(context.Background(), "SELECT result->>'winner' FROM tasks WHERE id = 1").Scan(&winner)
	if err != nil {
		t.Fatal(err)
	}
	if winner != "red" {
		t.Fatalf("got winner %q, want red", winner)
	}
}

func TestBadTaskFailsAfterThreeTries(t *testing.T) {
	d := newTest(t)
	addTasks(t, d, 1)
	for range 3 {
		if code, _ := call(d.claim, ""); code != http.StatusOK {
			t.Fatalf("claim: got %d, want 200", code)
		}
		if code, _ := call(d.report, `{"id":1,"result":{"error":"bad settings"}}`); code != http.StatusOK {
			t.Fatalf("report: got %d, want 200", code)
		}
	}
	if code, _ := call(d.claim, ""); code != http.StatusNoContent {
		t.Fatalf("4th claim: got %d, want 204", code)
	}
	var status string
	err := d.db.QueryRow(context.Background(), "SELECT status FROM tasks WHERE id = 1").Scan(&status)
	if err != nil {
		t.Fatal(err)
	}
	if status != "failed" {
		t.Fatalf("got status %q, want failed", status)
	}
}

func TestNoTaskIsClaimedTwice(t *testing.T) {
	d := newTest(t)
	addTasks(t, d, 200)

	var mu sync.Mutex
	var wg sync.WaitGroup
	seen := map[int]int{} // task ID -> how many times it was claimed

	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				code, body := call(d.claim, "")
				if code != http.StatusOK {
					return
				}
				var claimed task.Task
				if err := json.Unmarshal([]byte(body), &claimed); err != nil {
					t.Errorf("unmarshal: %v", err)
					return
				}
				mu.Lock()
				seen[claimed.ID]++
				mu.Unlock()

				if code, _ := call(d.report, fmt.Sprintf(`{"id":%d,"result":{"winner":"red"}}`, claimed.ID)); code != http.StatusOK {
					t.Errorf("report: got %d, want 200", code)
					return
				}
			}
		}()
	}
	wg.Wait()

	if len(seen) != 200 {
		t.Fatalf("got %d unique tasks, want 200", len(seen))
	}
	for id, count := range seen {
		if count != 1 {
			t.Errorf("task %d claimed %d times, want 1", id, count)
		}
	}
}
