# Claude Code and Codex

The owner asked for adapters for both agents, with codey as a reference, and that everything an agent starts is stopped after its turn. Codex reviewed them. During the reviews, the owner chose the default agents (Claude Code plans and reviews, Codex implements) and models (`opus`, `gpt-6.2-sol`).

Both adapters also ran with the real programs: a small task with a continued conversation each, and two complete small projects, one with Claude Code and one with Codex as the implementer.

## Correctness, first round

1. **High — A detached process with a clean environment survives the turn** (`internal/agent/cli/processes.go:73`)

   A test harness can start a server in a new session with a minimal environment, then exit. Once the parent exits, the server has no turn marker, has a different process group, and has no parent the cleanup can associate with the turn. It can keep a port open or write into the repo during the next turn. This also exceeds the documented exception for macOS system binaries. Reproduced with a real detached test helper and a controlled process listing.

   Response: FIXED as far as possible. During the turn, the groups of all descendants are noted every two seconds. The rest is a known limit.

2. **Medium — Startup cleanup can kill a different server’s turn** (`internal/agent/cli/processes.go:21`)

   Two servers using DATA_DIR=/srv/pb and DATA_DIR=/srv/pb/second acquire separate locks. Starting the first server matches the second server’s active turns by prefix and kills them. The same comparison also misses the original server’s leftovers when it restarts through a symlink to its data directory. Reproduced both cases with real test processes and controlled process listings.

   Response: FIXED. The cleanup matches the `projects` folder, with symbolic links resolved.

3. **Medium — A failed Claude resume can cause usage to be counted twice** (`internal/agent/claude/claude.go:244`)

   A resumed conversation has already recorded $0.50 and 100 input tokens. If a startup error reports zero cost and no model usage, the adapter saves zero as the new baseline. When the same conversation next reports cumulative totals of $0.70 and 140 tokens, the adapter charges the full totals to that turn. Reproduced with a fake Claude stream. The retry recorded $0.70 and 140 tokens, with an expected increment of $0.20 and 40 tokens.

   Response: FIXED. An ending without cost and models leaves the totals as they were.

4. **Medium — A Codex reset in the current minute can pause every Codex turn for a day** (`internal/agent/cli/cli.go:206`)

   If the adapter processes “try again at 10:46 AM” at 10:46:10, the clock parser advances the reset to tomorrow. This can happen when the displayed reset has already begun or when process cleanup crosses into the reset minute. The engine applies that deadline to every project using Codex. Reproduced with a fixed clock. The hold was 23 hours, 59 minutes, and 50 seconds.

   Response: FIXED. A time that has just passed is returned as it is.

5. **Low — Failed login checks can leave both agents selectable** (`internal/agent/cli/cli.go:86`)

   If the CLI exits because its credentials file is unreadable, both adapters report it as available. The UI lets the user select it, and the engine’s refresh after the turn fails reaches the same answer, so the turn follows the ordinary retry path. Reproduced with both fake CLIs returning a credential permission error.

   Response: DECLINED. Only a clear answer counts as logged out, so that a change in a status command doesn't make a working agent unusable.

## Correctness, second round

1. **High — Restart forgets detached process groups the watcher already found** (`internal/agent/cli/processes.go:31`)

   A test harness starts a server in its own session with a clean environment and stays alive for four seconds. The watcher sees the server’s group. If the harness then exits and projectbuilder is killed before cleanup, startup loses that in-memory record and leaves the server running. The next turn can encounter its occupied port or race with its writes. This exceeds the documented two-second exception. Reproduced with a real detached helper and a controlled process listing.

   Response: DECLINED, and described as a known limit. Process and group numbers are used again, so stopping stored ones could hit an unrelated program.

2. **Medium — Startup cleanup still misidentifies which server owns a turn** (`internal/agent/cli/processes.go:32`)

   With data directories at `/srv/pb` and `/srv/pb/projects/dev`, the servers hold separate locks, but starting the first matches and kills the second’s active turn. On a case-insensitive volume, the reverse failure occurs when the same server restarts with `data` instead of `Data`. Both spellings reach the same directory, but the marker comparison misses the leftover process. Reproduced both cases with real helpers and controlled process listings.

   Response: DECLINED. The `projects` folder belongs to the app, so no other data directory belongs in it. With another spelling, leftovers are missed, but nothing else is stopped.

3. **Medium — A reset just before midnight can pause all turns for nearly a day** (`internal/agent/cli/cli.go:211`)

   If Codex says “try again at 11:59 PM” and cleanup finishes at 12:00:02 AM, the parser returns 11:59 PM on the new day. The engine holds every Codex project for 23 hours, 58 minutes, and 58 seconds even though the reset passed 62 seconds earlier. Reproduced with a fixed clock.

   Response: FIXED.

4. **Low — An unreadable credentials file still leaves the agent selectable** (`internal/agent/cli/cli.go:91`)

   When the login probe exits with a credentials permission error, both adapters report availability. The UI can accept that agent, and the engine’s refresh after a failed turn can return the same answer. The fail-open behavior is deliberate, but the published `Available` contract still describes it as reporting whether the agent is logged in. Reproduced both availability results with fake CLIs.

   Response: DECLINED as before. The contract now says so.

## Cleanup, first round

1. **Rebuild each reset candidate from the parsed clock time** (`internal/agent/cli/cli.go:211`)

   Starting from yesterday can carry a daylight-saving adjustment into a day where the requested time exists. At midnight on March 9, 2026 in America/New_York, a reset of 02:30 returns 01:30 because yesterday skipped 02:30 and `AddDate` carries the normalized hour forward. Build each candidate from the original hour and minute, skip candidates that normalize to a different clock time, and keep the five-minute lookback. This takes about the same number of lines.

   Response: FIXED. Nonexistent times are not skipped, because no service announces a reset at one.

2. **Describe cleanup in terms of what the process scan can identify** (`docs/architecture/README.md:107`)

   A parent exiting within two seconds does not decide whether a process escapes. A scan may already have recorded its group, or another marked process may still connect it to the turn. At restart, visible markers identify the initial processes and the scan follows group and descendant links. Use those rules in Known limits, then replace the unconditional promises in Running a CLI and Restart with a link to that limit. About 50 words saved across the three paragraphs.

   Response: DONE.

3. **Track observed groups once per process scan** (`internal/agent/cli/processes.go:100`)

   `search.look` adds newly matched groups during the scan, then clears the group list and reconstructs it from the same matches. Keep the prior groups as seeds and collect observed groups in a fresh set as matches are found. Replace the seeds with that set at the end and return the matched PIDs directly, since `stop` uses only the PID. About 10 lines saved, with group discovery and expiry expressed in one place.

   Response: DONE.

4. **Put the availability rule in the interface** (`internal/agent/agent.go:15`)

   The current wording matches the CLI probes, but the architecture checklist still reads as requiring positive confirmation of login. Say that `Available` reports readiness, that CLI adapters require an executable and assume login when the probe is inconclusive, and that the call must return when its context ends. Use the same wording in the interface and architecture excerpt, and drop the repeated adapter comments. About 2–4 lines saved.

   Response: DONE.

5. **Share the adapter test fixtures** (`internal/agent/claude/claude_test.go:15`)

   Move the common turn fixture and the availability test loop into `clitest`. Leave the probe scripts and expected verdicts in each adapter, and set `ReadDirs` in the Claude test that checks `--add-dir`. This preserves the separate protocol checks and saves about 8–10 lines.

   Response: DONE.

6. **Use Codex usage totals as the completion marker** (`internal/agent/codex/codex.go:67`)

   `turn.completed` always sets `s.totals`, even when all counts are zero, and no other event sets it. Check `s.totals != nil` and remove the parallel `completed` field and assignment. Two lines saved and one fewer state value to keep in sync.

   Response: DONE.

7. **Fold the stale agent roadmap into the current agent list** (`docs/architecture/README.md:54`)

   The next row still lists Claude Code and Codex as future work. Append that agy and Grok are planned to the Agents row and delete the roadmap row. One line saved.

   Response: DONE.

## Cleanup, second round

1. **Keep PID and group membership checks constant-time** (`internal/agent/cli/processes.go:111`)

   Using `slices.Contains` on `found` makes PID membership checks quadratic, and `groups` now retains a duplicate entry for every matched member of the same group. In a synthetic scan of 5,000 processes in one tracked group, runtime rose from about 0.50 ms staged to 10 ms unstaged. Use sets for matched PIDs and observed groups, and build the returned PID slice from the matched set. This preserves the scan rules in roughly the same number of lines.

   Response: FIXED.

2. **Handle both occurrences of a repeated reset time** (`internal/agent/cli/cli.go:212`)

   At 01:25 EST on November 1, 2026 in New York, a reset of 01:30 is five minutes away. `time.Date` picks the earlier 01:30 EDT, so `NextClock` returns 01:30 the next day. This also fails in the staged version. Consider both occurrences on a fall-back day and apply the existing five-minute lookback to them before rolling forward.

   Response: FIXED.

3. **Describe cleanup using the links the scan can follow** (`docs/architecture/README.md:106`)

   The Known limits paragraph still says that a process with a hidden marker escapes if its parent exits before the scan. A marked peer in the same process group can still identify it, including on restart. Describe the scan as starting from visible markers and any remembered groups, then following descendant and group links. Restart loses the remembered groups. This saves roughly 25 words.

   Response: DONE.

4. **Include the cancellation requirement in the adapter guide** (`docs/architecture/04-agents.md:16`)

   The architecture excerpt omits the requirement for `Available` to return when its context ends. Use the same concise comment in the interface and excerpt, then have checklist step 6 refer to that contract. This keeps the documentation about the same length.

   Response: DONE.

The author tested the fixes of this last round, and they were not reviewed again.
