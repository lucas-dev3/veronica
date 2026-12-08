package workflows

import "regexp"

// refPattern matches {{name}}; the name has no braces or whitespace.
var refPattern = regexp.MustCompile(`\{\{([^{}\s]+)\}\}`)

// Refs returns the names referenced as {{name}}, in order, without repeats.
func Refs(text string) []string {
	var names []string
	seen := map[string]bool{}
	for _, m := range refPattern.FindAllStringSubmatch(text, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			names = append(names, m[1])
		}
	}
	return names
}

// Render replaces {{name}} with vars[name] in a single pass: inserted values
// are never expanded again, and names without a value stay as written.
func Render(text string, vars map[string]string) string {
	return refPattern.ReplaceAllStringFunc(text, func(m string) string {
		if v, ok := vars[m[2:len(m)-2]]; ok {
			return v
		}
		return m
	})
}
