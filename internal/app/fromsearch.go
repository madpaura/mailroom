package app

import (
	"strconv"
	"strings"

	"mailroom/internal/store"
)

// RuleFromSearch turns a search into a rule that picks the same messages.
// Parts that say nothing about a new message (its folder, date or read state)
// come back in skipped. It mirrors store.Parse; a test compares the two.
func RuleFromSearch(q string) (r *Rule, skipped []string) {
	r = &Rule{Name: strings.TrimSpace(q), Enabled: true, Conds: []Cond{}, Actions: []Action{{Do: "move"}}}
	skipped = []string{}
	fields := map[string]string{"from": "from", "to": "to", "cc": "to", "subject": "subject", "filename": "filename", "body": "body"}
	var groups [][]Cond // alternatives joined by OR
	var texts []string
	or := false
	words := store.Words(q)
	for i, w := range words {
		if w == "OR" && len(groups) > 0 {
			or = true
			continue
		}
		if w == "AND" {
			continue
		}
		whole := w
		not := len(w) > 1 && w[0] == '-'
		if not {
			w = w[1:]
		}
		key, val := "", w
		if k := strings.IndexByte(w, ':'); k > 0 && !strings.HasPrefix(w, `"`) {
			key, val = strings.ToLower(w[:k]), w[k+1:]
		}
		phrase := strings.Contains(val, `"`)
		val = strings.ReplaceAll(val, `"`, "")
		if val == "" && key != "" {
			continue
		}
		switch key {
		case "has":
			if v := strings.ToLower(val); strings.HasPrefix(v, "att") || v == "file" {
				op := "yes"
				if not {
					op = "no"
				}
				r.Conds = append(r.Conds, Cond{"files", op, ""})
				continue
			}
			skipped = append(skipped, whole)
			continue
		case "larger", "smaller":
			op := "over"
			if (key == "smaller") != not {
				op = "under"
			}
			r.Conds = append(r.Conds, Cond{"size", op, strconv.FormatFloat(float64(store.ParseSize(val))/(1<<20), 'f', -1, 64)})
			continue
		case "in", "folder", "is", "label", "after", "since", "newer", "before", "older", "newer_than", "older_than":
			if !strings.EqualFold(val, "anywhere") {
				skipped = append(skipped, whole)
			}
			continue
		}
		field := fields[key]
		if field == "" {
			field, val = "anywhere", strings.ReplaceAll(w, `"`, "")
		}
		val = strings.Join(strings.Fields(strings.NewReplacer(",", " ", ";", " ").Replace(val)), " ") // commas and semicolons separate alternatives
		if strings.TrimSpace(foldWords(val)) == "" {
			continue
		}
		// Search finds beginnings of the last word, so the rule does too.
		if i == len(words)-1 && !phrase && len([]rune(val)) >= 2 {
			val = strings.TrimRight(val, "*") + "*"
		}
		if not {
			r.Conds = append(r.Conds, Cond{field, "nowords", val})
			continue
		}
		c := Cond{field, "words", val}
		if n := len(groups) - 1; or {
			groups[n] = append(groups[n], c)
			texts[n] += " OR " + whole
			or = false
		} else {
			groups = append(groups, []Cond{c})
			texts = append(texts, whole)
		}
	}
	for i, g := range groups {
		same, vals := true, []string{}
		for _, c := range g {
			same = same && c.Field == g[0].Field
			vals = append(vals, c.Value)
		}
		switch {
		case same:
			r.Conds = append(r.Conds, Cond{g[0].Field, "words", strings.Join(vals, ", ")})
		case len(groups) == 1 && len(r.Conds) == 0:
			r.Any, r.Conds = true, g
		default: // a rule is all or any, it cannot mix alternatives over different fields with more conditions
			skipped = append(skipped, "("+texts[i]+")")
		}
	}
	if len(r.Conds) == 0 {
		r.Conds = []Cond{{"from", "contains", ""}}
	}
	return r, skipped
}
