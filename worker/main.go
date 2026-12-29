package main

import (
	"arcc-batch/task"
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

// 向 Google 要身份证明，只在云上有用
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

// 发 POST，https 的地址就带上身份证明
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

func report(id int, res task.Result) error {
	body, err := json.Marshal(task.Report{ID: id, Result: res})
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

func runMatch(config string) (task.Result, error) {
	var res task.Result
	cmd := exec.Command("node", "match.mjs", "--jobs")
	cmd.Dir = env("SIM_DIR", "../match_sim/headless")
	cmd.Stdin = strings.NewReader(config)
	out, err := cmd.Output()
	if err != nil {
		return res, err
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return res, err
	}
	return res, nil
}

var server = env("SERVER", "http://localhost:8080")

// 返回：任务、有没有拿到、出没出错
func claim() (task.Task, bool, error) {
	var t task.Task
	resp, err := post("/claim", nil)
	if err != nil {
		return t, false, err // 连不上 dispatcher
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return t, false, nil // 204，现在没活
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
	maxIdle, err := time.ParseDuration(env("MAX_IDLE", "0"))
	lastWork := time.Now()
	if err != nil {
		fmt.Println("MAX_IDLE:", err)
		return
	}
	for {
		if maxIdle > 0 && time.Since(lastWork) > maxIdle {
			fmt.Println("idle too long, exit")
			return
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
		res, err := runMatch(t.Config)
		if err != nil {
			res.Error = err.Error()
		}
		fmt.Printf("result: %+v\n", res)
		if err := report(t.ID, res); err != nil {
			fmt.Printf("report error: %v\n", err)
			continue
		}
		lastWork = time.Now()
	}

}
