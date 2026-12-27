package cloud

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	yaml3 "gopkg.in/yaml.v3"
)

// WatchDNSRecordTypes are the DNS record types Kool Watch can follow
var WatchDNSRecordTypes = []string{"A", "AAAA", "CNAME", "MX", "NS", "TXT", "CAA"}

// watchKeys are the keys of the watch block of kool.cloud.yml
var watchKeys = []string{"path", "expect", "contains", "not_contains", "slow_ms", "alert_delay_minutes", "dns"}

// Limits of the watch block, as Kool Watch takes them
const (
	watchMaxPathLength     = 2048
	watchMaxTextLength     = 1000
	watchMaxExpectedCodes  = 20
	watchMinSlowMS         = 100
	watchMaxSlowMS         = 30000
	watchMaxAlertDelayMins = 60
)

var watchPathPattern = regexp.MustCompile(`^/[^\s#]*$`)

// WatchConfig is the watch block of kool.cloud.yml: Kool Watch checks the
// environment once it deploys. `watch: true` is every default (nil fields).
type WatchConfig struct {
	Path              *string
	Expect            []int
	Contains          *string
	NotContains       *string
	SlowMS            *int
	AlertDelayMinutes *int
	DNS               []string
}

// Payload is the block as PUT watch/environments/{domain}/config takes it:
// only what the file sets, so Kool Watch's defaults apply to the rest
func (w *WatchConfig) Payload() map[string]any {
	payload := map[string]any{}
	if w == nil {
		return payload
	}

	if w.Path != nil {
		payload["path"] = *w.Path
	}
	if w.Expect != nil {
		payload["expected"] = w.Expect
	}
	if w.Contains != nil {
		payload["contains"] = *w.Contains
	}
	if w.NotContains != nil {
		payload["not_contains"] = *w.NotContains
	}
	if w.SlowMS != nil {
		payload["slow_ms"] = *w.SlowMS
	}
	if w.AlertDelayMinutes != nil {
		payload["alert_delay_minutes"] = *w.AlertDelayMinutes
	}
	if w.DNS != nil {
		payload["dns"] = w.DNS
	}

	return payload
}

// WatchConfigError lists everything wrong with the watch block, each with
// the file, line and column it is on
type WatchConfigError struct {
	Issues []string
}

func (e *WatchConfigError) Error() string {
	return "the watch block of kool.cloud.yml is not valid:\n  " + strings.Join(e.Issues, "\n  ") +
		"\nSee the watch reference: " + ConfigReferenceURL + "#watch"
}

// ParseWatchConfig reads the top-level watch block of kool.cloud.yml (its
// content; filename names it in the errors). It is nil when the file has
// no block, or `watch: false`; an error lists every problem in the block.
func ParseWatchConfig(filename string, content []byte) (watch *WatchConfig, err error) {
	var doc yaml3.Node

	if yaml3.Unmarshal(content, &doc) != nil || len(doc.Content) == 0 {
		// not YAML at all: the rest of the deploy reports it
		return
	}

	root := resolveAlias(doc.Content[0])
	if root.Kind != yaml3.MappingNode {
		return
	}

	key, value := mappingValue(root, "watch")
	if value == nil {
		return
	}

	p := watchParser{filename: filename}
	watch = p.parse(key, resolveAlias(value))

	if len(p.issues) > 0 {
		return nil, &WatchConfigError{Issues: p.issues}
	}

	return
}

type watchParser struct {
	filename string
	issues   []string
}

func (p *watchParser) fail(node *yaml3.Node, format string, args ...any) {
	p.issues = append(p.issues, fmt.Sprintf("%s:%d:%d: ", p.filename, node.Line, node.Column)+fmt.Sprintf(format, args...))
}

func (p *watchParser) parse(key, value *yaml3.Node) *WatchConfig {
	switch value.Kind {
	case yaml3.ScalarNode:
		if value.Tag == "!!bool" {
			if enabled, _ := strconv.ParseBool(value.Value); enabled {
				return &WatchConfig{}
			}
			return nil
		}
		if value.Tag == "!!null" {
			p.fail(key, "`watch` is empty: write `watch: true` for the defaults, or a map of settings (%s)", strings.Join(watchKeys, ", "))
			return nil
		}
		p.fail(value, "`watch` must be true or a map of settings; got %q", value.Value)
		return nil

	case yaml3.MappingNode:
	default:
		p.fail(value, "`watch` must be true or a map of settings (%s)", strings.Join(watchKeys, ", "))
		return nil
	}

	watch := &WatchConfig{}

	pairs, cycle := mappingPairs(value)
	if cycle != nil {
		p.fail(cycle, "`watch` merges itself (`<<`): merge another mapping into it")
	}

	for _, pair := range pairs {
		k, v := pair[0], resolveAlias(pair[1])

		switch k.Value {
		case "path":
			if s, ok := p.text(k, v, watchMaxPathLength); ok {
				if !watchPathPattern.MatchString(s) {
					p.fail(v, "watch.path must start with / and have no spaces nor #; got %q", s)
				} else {
					watch.Path = &s
				}
			}

		case "expect":
			watch.Expect = p.expect(v)

		case "contains":
			if s, ok := p.text(k, v, watchMaxTextLength); ok {
				watch.Contains = &s
			}

		case "not_contains":
			if s, ok := p.text(k, v, watchMaxTextLength); ok {
				watch.NotContains = &s
			}

		case "slow_ms":
			if n, ok := p.integer(k, v, watchMinSlowMS, watchMaxSlowMS); ok {
				watch.SlowMS = &n
			}

		case "alert_delay_minutes":
			if n, ok := p.integer(k, v, 0, watchMaxAlertDelayMins); ok {
				watch.AlertDelayMinutes = &n
			}

		case "dns":
			watch.DNS = p.dns(v)

		default:
			issue := fmt.Sprintf("`%s` is not a watch setting (they are: %s)", k.Value, strings.Join(watchKeys, ", "))
			if suggestion := closestKey(k.Value, watchKeys); suggestion != "" {
				issue = fmt.Sprintf("`%s` is not a watch setting; did you mean `%s`? (they are: %s)", k.Value, suggestion, strings.Join(watchKeys, ", "))
			}
			p.fail(k, "%s", issue)
		}
	}

	return watch
}

// text is a non-empty string of at most max characters
func (p *watchParser) text(key, value *yaml3.Node, max int) (string, bool) {
	if value.Kind != yaml3.ScalarNode || value.Tag != "!!str" {
		p.fail(value, "watch.%s must be a text; quote it", key.Value)
		return "", false
	}
	if strings.TrimSpace(value.Value) == "" {
		p.fail(value, "watch.%s is empty: remove it, or set a value", key.Value)
		return "", false
	}
	if len([]rune(value.Value)) > max {
		p.fail(value, "watch.%s is longer than %d characters", key.Value, max)
		return "", false
	}
	return value.Value, true
}

// integer is a whole number from min to max
func (p *watchParser) integer(key, value *yaml3.Node, min, max int) (int, bool) {
	n, err := strconv.Atoi(value.Value)
	if value.Kind != yaml3.ScalarNode || value.Tag != "!!int" || err != nil || n < min || n > max {
		p.fail(value, "watch.%s must be a whole number from %d to %d; got %s", key.Value, min, max, describeNode(value))
		return 0, false
	}
	return n, true
}

// expect is one HTTP status code, or a list of them
func (p *watchParser) expect(value *yaml3.Node) (codes []int) {
	items := []*yaml3.Node{value}
	if value.Kind == yaml3.SequenceNode {
		items = value.Content
		if len(items) == 0 {
			p.fail(value, "watch.expect is an empty list: remove it, or list the status codes")
			return nil
		}
		if len(items) > watchMaxExpectedCodes {
			p.fail(value, "watch.expect lists more than %d status codes", watchMaxExpectedCodes)
			return nil
		}
	}

	codes = []int{}
	for _, item := range items {
		item = resolveAlias(item)
		code, err := strconv.Atoi(item.Value)
		if item.Kind != yaml3.ScalarNode || item.Tag != "!!int" || err != nil || code < 100 || code > 599 {
			p.fail(item, "watch.expect takes HTTP status codes from 100 to 599, as `expect: 200` or `expect: [200, 301]`; got %s", describeNode(item))
			continue
		}
		codes = append(codes, code)
	}

	return
}

// dns is a list of known DNS record types, upper-cased, without repeats
func (p *watchParser) dns(value *yaml3.Node) (types []string) {
	if value.Kind != yaml3.SequenceNode {
		p.fail(value, "watch.dns must be a list of DNS record types, as `dns: [A, MX]`; got %s", describeNode(value))
		return nil
	}
	if len(value.Content) == 0 {
		p.fail(value, "watch.dns is an empty list: remove it, or list the record types (%s)", strings.Join(WatchDNSRecordTypes, ", "))
		return nil
	}

	types = []string{}
	seen := map[string]bool{}
	for _, item := range value.Content {
		item = resolveAlias(item)
		recordType := strings.ToUpper(strings.TrimSpace(item.Value))
		if item.Kind != yaml3.ScalarNode || !knownDNSType(recordType) {
			p.fail(item, "watch.dns: %s is not a DNS record type Kool Watch follows (%s)", describeNode(item), strings.Join(WatchDNSRecordTypes, ", "))
			continue
		}
		if !seen[recordType] {
			seen[recordType] = true
			types = append(types, recordType)
		}
	}

	return
}

func knownDNSType(recordType string) bool {
	for _, known := range WatchDNSRecordTypes {
		if recordType == known {
			return true
		}
	}
	return false
}

// describeNode is how an error quotes a value it refused
func describeNode(node *yaml3.Node) string {
	switch node.Kind {
	case yaml3.MappingNode:
		return "a map"
	case yaml3.SequenceNode:
		return "a list"
	}
	if node.Tag == "!!null" {
		return "nothing"
	}
	return strconv.Quote(node.Value)
}

func resolveAlias(node *yaml3.Node) *yaml3.Node {
	for node != nil && node.Kind == yaml3.AliasNode {
		node = node.Alias
	}
	return node
}

// mappingPairs are the key and value nodes of a mapping, with the keys a
// YAML merge (`<<: *anchor`) brings in; a key written in the mapping wins
// over a merged one. A merge of a mapping into itself (`&w {<<: *w}`) is
// left out, and cycle is the merge key that made it; the same mapping
// merged twice, side by side, is no cycle.
func mappingPairs(mapping *yaml3.Node) (pairs [][2]*yaml3.Node, cycle *yaml3.Node) {
	return collectPairs(mapping, map[*yaml3.Node]bool{})
}

func collectPairs(mapping *yaml3.Node, merging map[*yaml3.Node]bool) (pairs [][2]*yaml3.Node, cycle *yaml3.Node) {
	merging[mapping] = true
	defer delete(merging, mapping)

	written := map[string]bool{}
	var merged [][2]*yaml3.Node

	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i], mapping.Content[i+1]

		if key.Tag == "!!merge" || key.Value == "<<" {
			value = resolveAlias(value)
			sources := []*yaml3.Node{value}
			if value != nil && value.Kind == yaml3.SequenceNode {
				sources = value.Content
			}
			for _, source := range sources {
				if source = resolveAlias(source); source == nil || source.Kind != yaml3.MappingNode {
					continue
				}
				if merging[source] {
					if cycle == nil {
						cycle = key
					}
					continue
				}
				more, inner := collectPairs(source, merging)
				merged = append(merged, more...)
				if cycle == nil {
					cycle = inner
				}
			}
			continue
		}

		written[key.Value] = true
		pairs = append(pairs, [2]*yaml3.Node{key, value})
	}

	for _, pair := range merged {
		if !written[pair[0].Value] {
			written[pair[0].Value] = true
			pairs = append(pairs, pair)
		}
	}

	return
}

// mappingValue is the key and value nodes of key in a mapping; nil when
// it is not there
func mappingValue(mapping *yaml3.Node, key string) (*yaml3.Node, *yaml3.Node) {
	pairs, _ := mappingPairs(mapping)
	for _, pair := range pairs {
		if pair[0].Value == key {
			return pair[0], pair[1]
		}
	}
	return nil, nil
}
