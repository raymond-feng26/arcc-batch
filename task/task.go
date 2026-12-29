package task

type Task struct {
	ID     int    `json:"id"`
	Config string `json:"config"`
}

type Result struct {
	Seed   int            `json:"seed"`
	Vp     map[string]int `json:"vp"`
	Winner string         `json:"winner"`
	Error  string         `json:"error"`
}

type Report struct {
	ID     int    `json:"id"`
	Result Result `json:"result"`
	Worker string `json:"worker"`
	RunMs  int64  `json:"run_ms"`
}
