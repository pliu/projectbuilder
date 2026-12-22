package engine

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

const parallelReviewThreshold = 4

// Count each signal once across the task. A single large file or a large
// suite of tests should not, on its own, trigger a second agent.
var reviewSignals = [...]struct {
	points int
	label  string
	match  *regexp.Regexp
}{
	{parallelReviewThreshold, "concurrency", regexp.MustCompile(`(?i)\b(go\s+(func\b|[\w.]+\()|(?:sync\.|atomic\.|chan|mutex|rwmutex|waitgroup|lock|unlock|semaphore|goroutine|thread|spawn|synchronized|cancel|withcancel|abortcontroller|concurrent|async|await)\b)`)},
	{parallelReviewThreshold, "persistence", regexp.MustCompile(`(?i)\b(sqlite\w*|sql\.|db\.|database|transaction|beginTx|rollback|commit|migrations?|alter table|create table|insert into|delete from|writefile|write_file|fsync)\b`)},
	{parallelReviewThreshold, "timing or retries", regexp.MustCompile(`(?i)timeout|deadline|retries|retry|backoff|distributed|time\.(after|tick|newtimer|newticker)|setinterval|settimeout`)},
	{2, "public API", regexp.MustCompile(`(?m)^\s*(export\s|pub\s|public\s|interface\s|type\s+[A-Z]\w*\s|func\s+(\([^)]*\)\s*)?[A-Z]\w*\s*\(|class\s+[A-Z]|rpc\s)`)},
}

var testPath = regexp.MustCompile(`(?i:(^|/)(__tests__|tests?|testdata|specs?|e2e|fixtures?)/|(^|/|[._-])(tests?|spec)[._-])|Tests?\.[^.]+$`)

func reviewRisk(diff string) (int, string) {
	var matched [len(reviewSignals)]bool
	var files, lines int
	var file string
	var inHunk, production, tests bool
	for line := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			file, inHunk, production = "", false, false
		case !inHunk && (strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ")):
			if name := strings.TrimSuffix(line[4:], "\t"); name != "/dev/null" {
				file = name
			}
		case strings.HasPrefix(line, "@@ "):
			if !inHunk && file != "" {
				switch {
				case testPath.MatchString(file):
					tests = true
				case productionFile(file):
					production = true
					files++
				}
			}
			inHunk = true
		case production && len(line) > 1 && (line[0] == '+' || line[0] == '-'):
			code := strings.TrimSpace(line[1:])
			if code == "" || strings.HasPrefix(code, "//") || strings.HasPrefix(code, "# ") {
				continue
			}
			lines++
			for n, signal := range reviewSignals {
				if !matched[n] && signal.match.MatchString(line[1:]) {
					matched[n] = true
				}
			}
		}
	}
	if lines == 0 {
		return 0, ""
	}
	var score int
	var reasons []string
	for n, signal := range reviewSignals {
		if matched[n] {
			score += signal.points
			reasons = append(reasons, signal.label)
		}
	}
	if lines > 300 {
		score++
		reasons = append(reasons, "over 300 lines")
	}
	if files > 8 {
		score++
		reasons = append(reasons, "over 8 files")
	}
	if !tests {
		score += 2
		reasons = append(reasons, "no test changes")
	}
	return score, fmt.Sprintf("risk %d (%s)", score, strings.Join(reasons, ", "))
}

func productionFile(file string) bool {
	switch strings.ToLower(path.Ext(file)) {
	case ".go", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".py", ".rs", ".java", ".kt", ".kts", ".swift", ".rb", ".php", ".c", ".cc", ".cpp", ".h", ".hpp", ".cs", ".scala", ".dart", ".sql", ".sh", ".bash", ".lua", ".ex", ".exs", ".vue", ".svelte", ".proto", ".graphql", ".zig", ".m", ".mm", ".clj", ".fs", ".erl", ".pl", ".r", ".sol", ".tf":
		return true
	}
	return false
}
