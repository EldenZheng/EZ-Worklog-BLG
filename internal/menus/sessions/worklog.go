package sessions

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// worklogOf hands an answer to Log Work's form. link is the issue or pull
// request the user last named before it.
func (c *chat) worklogOf(answer, link string) {
	d := readWorklog(answer)
	d.Link = backend.OrDefault(link, backend.OrDefault(c.s.IssueURL, backend.LastIssueURL(answer)))
	shell.Hooks.FillWorklog(c.p.ui, d)
}

var (
	pointLine = regexp.MustCompile(`^\s*(?:[-*+•]|\d+[.)])\s+\S`)
	// leadLine heads the points under it: a heading, a line all in bold, or one
	// ending in a colon.
	leadLine = regexp.MustCompile(`^\s*(?:#{1,6}\s+\S.*|\*\*[^*]+\*\*:?|\S.*:(?:\*\*)?)\s*$`)
	fence    = regexp.MustCompile("^\\s*(?:```+|~~~+)\\s*(\\w*)")
	ruleLine = regexp.MustCompile(`^[\s|:-]+$`)
	duration = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(?:h|hrs?|hours?)\b(?:\s*(?:and\s+)?(\d+)\s*(?:m|mins?|minutes?)\b)?|(\d+(?:\.\d+)?)\s*(?:m|mins?|minutes?)\b`)
	number   = regexp.MustCompile(`\d+(?:\.\d+)?`)
	timeWord = regexp.MustCompile(`(?i)\b(?:log|time|total|duration|minutes|mins|hours)\b`)
	timeHead = regexp.MustCompile(`(?i)\b(?:time|minutes?|mins?|hours?|hrs?|duration)\b`)
	totalRow = regexp.MustCompile(`(?i)^\W*(?:grand\s+)?total\b`)
)

// shellFences are the code blocks that say what to run, such as the commit
// that goes with the work, rather than what was done.
var shellFences = map[string]bool{"bash": true, "sh": true, "shell": true, "powershell": true, "ps1": true, "cmd": true, "console": true, "bat": true}

func isTable(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "|") }

// looksLikeWorklog says an answer lists work done, rather than talking about it.
func looksLikeWorklog(answer string) bool {
	points := 0
	for _, line := range strings.Split(answer, "\n") {
		if pointLine.MatchString(line) {
			points++
		}
	}
	return points >= 2
}

// readWorklog takes the worklog out of an answer: its time table, its points
// and its minutes, without what the agent says around them. An answer that
// puts the worklog in a block to copy means the block.
func readWorklog(answer string) shell.WorklogDraft {
	lines := strings.Split(strings.ReplaceAll(answer, "\r\n", "\n"), "\n")
	if block := copyBlock(lines); block != nil {
		points, table := takeWorklog(block)
		if table == nil {
			_, table = takeWorklog(lines)
		}
		return shell.WorklogDraft{Table: join(table), Points: join(points), Minutes: readMinutes(table, lines)}
	}
	points, table := takeWorklog(lines)
	return shell.WorklogDraft{Table: join(table), Points: join(points), Minutes: readMinutes(table, lines)}
}

func join(lines []string) string { return strings.TrimSpace(strings.Join(lines, "\n")) }

// copyBlock is the first fenced block that holds points.
func copyBlock(lines []string) []string {
	start := -1
	for i, line := range lines {
		m := fence.FindStringSubmatch(line)
		switch {
		case m == nil:
		case start < 0:
			start = i + 1
		default:
			block := lines[start:i]
			start = -1
			if looksLikeWorklog(strings.Join(block, "\n")) && !shellFences[strings.ToLower(m[1])] {
				return block
			}
		}
	}
	return nil
}

// isTimeTable says a table is of where the time went, rather than of findings.
func isTimeTable(table []string) bool {
	if timeHead.MatchString(table[0]) {
		return true
	}
	for _, row := range table[1:] {
		if totalRow.MatchString(row) {
			return true
		}
	}
	return false
}

// takeWorklog splits lines into the points, with their headings, sub-points,
// queries and tables of findings, and the table of its time.
func takeWorklog(lines []string) (points, table []string) {
	var lead []string // a heading waiting for points under it
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if isTable(line) {
			end := i
			for end < len(lines) && isTable(lines[end]) {
				end++
			}
			if block := lines[i:end]; table == nil && isTimeTable(block) {
				table = block
			} else if len(points) > 0 && !isTimeTable(block) {
				points = append(append(points, lead...), block...)
			}
			lead = nil
			i = end - 1
			continue
		}
		if m := fence.FindStringSubmatch(line); m != nil {
			end := i + 1
			for end < len(lines) && fence.FindString(lines[end]) == "" {
				end++
			}
			// A query is part of the work once the points have begun.
			if len(points) > 0 && !shellFences[strings.ToLower(m[1])] {
				points = append(append(points, lead...), lines[i:min(end+1, len(lines))]...)
				lead = nil
			}
			i = end
			continue
		}
		switch {
		case strings.TrimSpace(line) == "":
			if lead == nil && len(points) > 0 && points[len(points)-1] != "" {
				points = append(points, "")
			}
		case pointLine.MatchString(line):
			points = append(append(points, lead...), strings.TrimRight(line, " \t"))
			lead = nil
		case line[0] == ' ' || line[0] == '\t':
			if len(points) > 0 && lead == nil {
				points = append(points, strings.TrimRight(line, " \t")) // more of the point above
			}
		case leadLine.MatchString(line) && !strings.Contains(strings.ToLower(line), "worklog"):
			lead = []string{strings.TrimSpace(line)}
		default:
			lead = nil // the agent talking
		}
	}
	return points, table
}

// readMinutes is the time an answer says to log: its table's total, else the
// table added up, else the first time named in a line about time. 0 is unknown.
func readMinutes(table, lines []string) int {
	hours := len(table) > 0 && regexp.MustCompile(`(?i)\b(?:hours?|hrs?)\b`).MatchString(table[0])
	cellMinutes := func(cell string) float64 {
		if m := spokenMinutes(cell); m > 0 {
			return m
		}
		n, _ := strconv.ParseFloat(number.FindString(cell), 64)
		if hours {
			n *= 60
		}
		return n
	}
	sum := 0.0
	for i, row := range table {
		if i == 0 || ruleLine.MatchString(row) {
			continue
		}
		cells := strings.Split(strings.Trim(row, "| "), "|")
		n := cellMinutes(cells[len(cells)-1])
		for _, cell := range cells {
			if totalRow.MatchString(cell) && n > 0 {
				return int(math.Round(n))
			}
		}
		sum += n
	}
	if sum > 0 {
		return int(math.Round(sum))
	}
	for _, line := range lines {
		if !pointLine.MatchString(line) && timeWord.MatchString(line) {
			if m := spokenMinutes(line); m > 0 {
				return int(math.Round(m))
			}
		}
	}
	return 0
}

// spokenMinutes reads the first time written with its unit: 1h 5m, 2.5 hours,
// 45 minutes.
func spokenMinutes(text string) float64 {
	m := duration.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	value := func(s string) float64 { n, _ := strconv.ParseFloat(s, 64); return n }
	return value(m[1])*60 + value(m[2]) + value(m[3])
}
