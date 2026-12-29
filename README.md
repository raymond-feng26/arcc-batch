# arcc-batch
 
Runs thousands of simulated robot matches in parallel to find out which strategy wins more often.
 
I wrote a [match simulator](https://github.com/raymond-feng26/ARCC-match-simulator-2026) for my robotics club's 3v3 competition. One match says very little about a strategy, because shots hit or miss at random. Seeing a 5 point difference in win rate takes about 1,600 matches per strategy, and that would keep one cloud worker busy for six to nine hours. With 50 workers it takes about ten minutes.
 
## How it works
 
```mermaid
flowchart LR
  user([curl]) -->|POST /experiments| D
  subgraph gcp [Google Cloud Run]
    D[Dispatcher<br/>service]
    W[Workers<br/>job, up to 50]
  end
  W -->|POST /claim| D
  W -->|POST /report| D
  D <--> P[(Postgres)]
```
 
- **Dispatcher** (Go): turns an experiment into one row per match, hands rows out, stores the scores and adds up the wins.
- **Worker** (Go): asks for a match, runs it in the simulator, reports the score, repeats. It exits when there has been nothing to do for a while.
- **Simulator** (Node): one line of settings in, one line of result out. The same seed always gives the same match.
 
A task moves from `idle` to `running` to `done`. If it keeps failing it ends up as `failed`.
 
## Results
 
**Speed.** 50 Cloud Run workers, with 1 vCPU each, finished 3,000 matches in 9 minutes 33 seconds, about 314 a minute.
 
To see how well that scales, I first compared it with a single worker. One run said 50 workers were 40x as fast, and another run of the same code said 60x, which can't be right. So I saved the run time and the worker for every match and ran 1,000 more:
 
| | Workers | Seconds per match |
|---|---:|---:|
| Faster group | 17 | 7.2 to 7.9 |
| Slower group | 33 | 10.5 to 12.8 |
 
No worker was in between, so it looks like Cloud Run gave me two kinds of machine. A single worker is a bad baseline, because the result depends on which kind it lands on. What I can measure directly is how much of their time the workers spent running matches: **94.8%**. The rest is claiming, reporting, and waiting for the last matches to finish.
 
**Two changes that helped.**
 
| Change | Before | After |
|---|---:|---:|
| Keep one Node process open instead of starting one per match (8 matches on one CPU core) | 37.8 s | 23.7 s |
| Insert all tasks in one SQL statement instead of one per row | 8.7 s for 400 rows | 1.6 s for 3,000 rows |
 
**Killing the workers.** I cancelled all 10 workers in the middle of a 200 match experiment, which left 10 matches unfinished. After starting new workers, all 200 matches finished. Those 10 took a second try, and every score was the same as in a run that was never interrupted.
 
**The question I started with.** Should our Sentry robot chase an enemy it sees, or keep patrolling?
 
| Strategy | Matches | Win rate |
|---|---:|---:|
| chase | 1,600 | 51.6% |
| patrol | 1,600 | 49.9% |
 
The difference is 1.6 points with a 95% interval of -1.8 to +5.1, so this doesn't show that either one is better. After the first 50 matches patrol was ahead, which is a good reason to run more than 50. The simulator still uses guesses for some robot settings, so this is about the simulator and not yet about the real robots.
 
## What happens when something fails
 
- **A worker dies.** Every task is handed out with a 30 second deadline. If no score comes back in time, the next worker that asks gets it.
- **A worker is slow and two scores come back.** The first one is kept. The seed fixes the match, so both would be the same anyway.
- **The dispatcher restarts.** All state is in Postgres, so it carries on where it stopped.
- **The settings are wrong.** The error is saved with the task, and it is marked `failed` after 3 tries.
- **The simulator crashes.** The worker reports the error and starts a new process.
- **An experiment is submitted twice.** Each experiment, strategy and seed can exist only once, so nothing runs again. Raising the number of seeds adds only the new matches.
 
Tasks are claimed with `SELECT ... FOR UPDATE SKIP LOCKED`, so two workers never get the same row, even with more than one dispatcher.
 
## Run it locally
 
You need Go 1.27, Node 18 or newer, and Postgres.
 
```bash
git clone https://github.com/raymond-feng26/ARCC-match-simulator-2026.git match_sim
git clone https://github.com/raymond-feng26/arcc-batch.git
(cd match_sim/headless && npm ci)
 
cd arcc-batch
createdb arcc
psql arcc -f schema.sql      # this drops an existing tasks table
go run ./dispatcher
```
 
In a second terminal, start one or more workers:
 
```bash
go run ./worker
```
 
In a third, submit an experiment and look at the results:
 
```bash
curl -X POST localhost:8080/experiments -d @experiments/bench-1.json
curl localhost:8080/experiments/bench-1
```
 
An experiment is a name, a number of seeds, and the red team's settings for each strategy. Blue always plays the default.
 
```json
{
  "name": "fight-mode",
  "seeds": 1600,
  "strategies": {
    "patrol": {"sentry": {"fight": {"mode": "patrol"}}},
    "chase":  {"sentry": {"fight": {"mode": "chase"}}}
  }
}
```
 
| Variable | Used by | Default |
|---|---|---|
| `DATABASE_URL` | dispatcher | local Postgres, database `arcc` |
| `PORT` | dispatcher | `8080` |
| `SERVER` | worker | `http://localhost:8080` |
| `SIM_DIR` | worker | `../match_sim/headless` |
| `MAX_IDLE` | worker | `0`, never exit. On Cloud Run I use `40s` |
 
## Tests
 
```bash
createdb arcc_test
go test -race ./...
```
 
They run against a real Postgres database and check that 50 clients never claim the same task, that expired tasks are handed out again, that a second report is ignored, and that a bad task stops after 3 tries. GitHub Actions runs them on every push.
 
## On Google Cloud
 
`./deploy.sh` runs the tests, builds both images and deploys them. The project, service and job names in it are mine.
 
The dispatcher is a private Cloud Run service. The workers are a Cloud Run job, so running 50 of them is one command:
 
```bash
gcloud run jobs execute worker --tasks 50 --wait
```
 
The database password is in Secret Manager. The dispatcher runs as an account that can read it, and the workers run as a different account that can only call the dispatcher. The database is hosted on Neon.
 
## Not done yet
 
- Results don't record which version of the simulator they came from.
 