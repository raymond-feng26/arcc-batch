package task

type Task struct {
	ID     int    `json:"id"`
	Config string `json:"config"`
}

type Result struct {
	Seed   int            `json:"seed"`
	Vp     map[string]int `json:"vp"`
	Winner string         `json:"winner"`
}

type Report struct {
	ID     int    `json:"id"`
	Result Result `json:"result"`
}
