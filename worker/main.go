package main

import (
	"arcc-batch/task"
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

var client = &http.Client{Timeout: 30 * time.Second}

type Sim struct {
	cmd *exec.Cmd
	in  io.WriteCloser // one line of settings per match
	out *bufio.Reader  // one line of result per match
}

func startSim() (*Sim, error) {
	cmd := exec.Command("node", "match.mjs", "--jobs")
	cmd.Dir = env("SIM_DIR", "../match_sim/headless")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &Sim{cmd: cmd, in: in, out: bufio.NewReader(out)}, nil
}

func (s *Sim) stop() {
	s.cmd.Process.Kill()
	s.cmd.Wait()
}

// identityToken asks the metadata server for a token the dispatcher will accept.
// It only works on Google Cloud.
func identityToken() (string, error) {
	url := "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/identity?audience=" + server
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("identity token: %s", resp.Status)
	}
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

// post sends a request to the dispatcher, with an identity token if it is on https.
func post(path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequest("POST", server+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(server, "https://") {
		token, err := identityToken()
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return client.Do(req)
}

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func report(rep task.Report) error {
	body, err := json.Marshal(rep)
	if err != nil {
		return err
	}

	resp, err := post("/report", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("report: %s", resp.Status)
	}
	return nil
}

func (s *Sim) runMatch(config string) (task.Result, error) {
	var res task.Result
	if _, err := fmt.Fprintln(s.in, config); err != nil {
		return res, err
	}
	line, err := s.out.ReadBytes('\n')
	if err != nil {
		return res, err
	}
	if err := json.Unmarshal(line, &res); err != nil {
		return res, err
	}
	return res, nil
}

var server = env("SERVER", "http://localhost:8080")

// claim asks for a task. The bool is false when there is nothing to do right now.
func claim() (task.Task, bool, error) {
	var t task.Task
	resp, err := post("/claim", nil)
	if err != nil {
		return t, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return t, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return t, false, fmt.Errorf("claim: %s", resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return t, false, err
	}
	return t, true, nil
}

func main() {
	worker := env("CLOUD_RUN_TASK_INDEX", "local")
	maxIdle, err := time.ParseDuration(env("MAX_IDLE", "0"))
	lastWork := time.Now()
	var sim *Sim
	if err != nil {
		fmt.Println("MAX_IDLE:", err)
		return
	}
	for {
		if maxIdle > 0 && time.Since(lastWork) > maxIdle {
			fmt.Println("idle too long, exit")
			return
		}
		if sim == nil {
			s, err := startSim()
			if err != nil {
				fmt.Printf("start sim error: %v\n", err)
				time.Sleep(time.Second)
				continue
			}
			sim = s
		}
		t, ok, err := claim()
		if err != nil {
			fmt.Printf("claim error: %v\n", err)
			time.Sleep(time.Second)
			continue
		}
		if !ok {
			fmt.Println("no task, sleep 1s")
			time.Sleep(time.Second)
			continue
		}
		fmt.Printf("got task: %+v\n", t)
		start := time.Now()
		res, err := sim.runMatch(t.Config)
		runMs := time.Since(start).Milliseconds()
		if err != nil {
			res.Error = err.Error()
			sim.stop()
			sim = nil
		}
		fmt.Printf("result: %+v\n", res)
		if err := report(task.Report{ID: t.ID, Result: res, Worker: worker, RunMs: runMs}); err != nil {
			fmt.Printf("report error: %v\n", err)
			continue
		}
		lastWork = time.Now()
	}

}
