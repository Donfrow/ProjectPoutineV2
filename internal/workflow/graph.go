package workflow

import (
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const (
	maxNodes  = 256
	maxExits  = 32
	maxIssues = 64
)

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

type Graph struct {
	Revision       string `json:"revision"`
	Channel        string `json:"channel"`
	Role           string `json:"role"`
	LoopBackNodeID string `json:"loopBackNodeId,omitempty"`
	Nodes          []Node `json:"nodes"`
}

type Node struct {
	ID             string            `json:"id"`
	Kind           string            `json:"kind"`
	Exits          map[string]string `json:"exits,omitempty"`
	Config         json.RawMessage   `json:"config,omitempty"`
	BasicTreatment []TreatmentStep   `json:"basicTreatment,omitempty"`
	Position       *Position         `json:"position,omitempty"`
	Width          *float64          `json:"width,omitempty"`
	Height         *float64          `json:"height,omitempty"`
	Comment        string            `json:"comment,omitempty"`
}

type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type TreatmentStep struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Target string `json:"target,omitempty"`
}

type Issue struct {
	Code    string `json:"code"`
	NodeID  string `json:"nodeId,omitempty"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

type graphIndex struct {
	nodes map[string]Node
	kinds map[string]NodeType
	start string
}

func (index graphIndex) reachable(start string) map[string]bool {
	return walk([]string{start}, func(id string) []string {
		targets := make([]string, 0, len(index.nodes[id].Exits))
		for _, target := range index.nodes[id].Exits {
			targets = append(targets, target)
		}
		return targets
	})
}

func walk(frontier []string, edges func(string) []string) map[string]bool {
	seen := make(map[string]bool)
	for len(frontier) > 0 {
		id := frontier[len(frontier)-1]
		frontier = frontier[:len(frontier)-1]
		if !seen[id] {
			seen[id] = true
			frontier = append(frontier, edges(id)...)
		}
	}
	return seen
}

// Validate checks the graph, palette and digital formula contracts.
// Referenced resources and publication policy belong to the owning services.
func Validate(graph Graph) []Issue {
	var issues []Issue
	add := func(code, id, field, message string) {
		if len(issues) < maxIssues {
			issues = append(issues, Issue{Code: code, NodeID: id, Field: field, Message: message})
		}
	}

	if !identifier.MatchString(graph.Revision) {
		add("invalid_revision", "", "revision", "Provide a revision identifier of 1 to 64 letters, digits, dots, underscores or hyphens.")
	}
	placement := graph.Channel + "/" + graph.Role
	validPlacement := slices.Contains(contexts, placement)
	if !validPlacement {
		add("invalid_context", "", "role", "Choose a supported workflow channel and role.")
	}
	if len(graph.Nodes) == 0 || len(graph.Nodes) > maxNodes {
		add("node_limit", "", "nodes", "A workflow must contain 1 to 256 nodes.")
		return issues
	}
	if HasFormulas(graph) {
		if problems := CheckDeclarations(graph, nil); len(problems) > 0 {
			return problems
		}
	}

	index := graphIndex{nodes: make(map[string]Node, len(graph.Nodes)), kinds: make(map[string]NodeType, len(nodeTypes))}
	for _, kind := range nodeTypes {
		index.kinds[kind.Kind] = kind
	}
	starts := 0
	for _, node := range graph.Nodes {
		if !identifier.MatchString(node.ID) {
			add("invalid_node_id", "", "id", "Every node needs a stable identifier of 1 to 64 letters, digits, dots, underscores or hyphens.")
			continue
		}
		if _, exists := index.nodes[node.ID]; exists {
			add("duplicate_node_id", node.ID, "id", "This node identifier is used more than once.")
			continue
		}
		index.nodes[node.ID] = node
		if node.Kind == "start" {
			starts++
			index.start = node.ID
		}
	}
	if starts != 1 {
		add("start_required", "", "nodes", "A workflow needs exactly one Initiator (Start).")
	}

	reverse := make(map[string][]string, len(graph.Nodes))
	var finishes []string
	for _, node := range graph.Nodes {
		if !identifier.MatchString(node.ID) {
			continue
		}
		kind, exists := index.kinds[node.Kind]
		if !exists {
			add("unknown_kind", node.ID, "kind", "Choose a node from the workflow catalog.")
			continue
		}
		if validPlacement && !supports(node.Kind, placement) {
			add("node_not_allowed", node.ID, "kind", kind.Name+" is unavailable for this workflow role and channel.")
		}
		if len(node.Exits) > maxExits {
			add("exit_limit", node.ID, "exits", "A node can have at most 32 exits.")
			continue
		}
		for _, required := range kind.RequiredExits {
			if node.Exits[required] == "" {
				add("required_exit", node.ID, required, "Connect the "+required+" exit.")
			}
		}
		keys := make([]string, 0, len(node.Exits))
		for exit := range node.Exits {
			keys = append(keys, exit)
		}
		sort.Strings(keys)
		dynamicCount := 0
		for _, exit := range keys {
			dynamic := isDynamicExit(kind.DynamicExit, exit)
			if !dynamic && !slices.Contains(kind.RequiredExits, exit) && !slices.Contains(kind.OptionalExits, exit) {
				add("unknown_exit", node.ID, "exits", "This node has an exit outside its catalog entry.")
				continue
			}
			if dynamic {
				dynamicCount++
			}
			target, targetExists := index.nodes[node.Exits[exit]]
			if !targetExists {
				add("target_missing", node.ID, exit, "Connect this exit to an existing node.")
			} else if target.Kind == "start" {
				add("target_is_start", node.ID, exit, "An exit cannot return to the Initiator.")
			} else {
				reverse[target.ID] = append(reverse[target.ID], node.ID)
			}
		}
		if node.Kind == "condition" && dynamicCount == 0 {
			add("branch_required", node.ID, "exits", "A Condition needs at least one branch as well as Otherwise.")
		}
		if node.Kind == "menu" && dynamicCount == 0 && node.Exits["noInput"] == "" && node.Exits["next"] == "" {
			add("menu_exit_required", node.ID, "exits", "Connect a digit, no-input or next exit.")
		}
		if kind.Terminal && node.Exits["next"] == "" {
			finishes = append(finishes, node.ID)
		}
		if detail := validateTreatment(node, graph.Channel); detail != "" {
			add("invalid_basic_treatment", node.ID, "basicTreatment", detail)
		}
	}

	if len(issues) > 0 {
		return issues
	}
	reachable := index.reachable(index.start)
	if graph.Role == "inQueue" {
		loop := graph.LoopBackNodeID
		if loop == "" || loop == index.start || !reachable[loop] ||
			!hasReturnEdge(reverse[loop], index.reachable(loop)) {
			add("loop_back_required", "", "loopBackNodeId", "Choose a reachable node with an explicit in-queue return path.")
		} else {
			finishes = append(finishes, loop)
		}
	} else if graph.LoopBackNodeID != "" {
		add("unexpected_loop_back", "", "loopBackNodeId", "Use this loop-back marker only in an in-queue treatment workflow.")
	}
	canFinish := walk(finishes, func(id string) []string { return reverse[id] })
	for _, node := range graph.Nodes {
		if !reachable[node.ID] {
			add("unreachable_node", node.ID, "exits", "Connect this node to a path from the Initiator.")
		} else if !canFinish[node.ID] {
			add("no_terminal_path", node.ID, "exits", "Connect a path to an explicit end or in-queue loop-back.")
		}
	}
	return issues
}

func hasReturnEdge(predecessors []string, reachable map[string]bool) bool {
	for _, id := range predecessors {
		if reachable[id] {
			return true
		}
	}
	return false
}

func isDynamicExit(category, exit string) bool {
	prefix, name, ok := strings.Cut(exit, ":")
	if !ok || prefix != category {
		return false
	}
	switch category {
	case "branch":
		return identifier.MatchString(name)
	case "digit":
		return len(name) == 1 && strings.Contains("0123456789*#", name)
	case "status":
		return len(name) == 3 && name[0] >= '1' && name[0] <= '5' &&
			name[1] >= '0' && name[1] <= '9' && name[2] >= '0' && name[2] <= '9'
	default:
		return false
	}
}

func validateTreatment(node Node, channel string) string {
	steps := node.BasicTreatment
	if len(steps) == 0 {
		return ""
	}
	if channel != "voice" || node.Kind != "enqueue" || len(steps) > maxNodes {
		return "Basic treatment belongs on a voice Enqueue node and can have at most 256 entries."
	}
	ids := make(map[string]bool, len(steps))
	kinds := make(map[string]TreatmentType, len(basicTreatment))
	for _, kind := range basicTreatment {
		kinds[kind.Kind] = kind
	}
	for _, step := range steps {
		if !identifier.MatchString(step.ID) || ids[step.ID] {
			return "Every basic treatment entry needs a unique stable identifier."
		}
		ids[step.ID] = true
	}
	if steps[len(steps)-1].Kind != "goTo" {
		return "The final basic treatment entry must be Go to."
	}
	for _, step := range steps {
		kind, ok := kinds[step.Kind]
		if !ok {
			return "Choose a step from the basic treatment catalog."
		}
		if kind.TargetNeeded && (!ids[step.Target] || step.Target == step.ID) {
			return "Connect Go to to another basic treatment entry."
		}
		if !kind.TargetNeeded && step.Target != "" {
			return "Only Go to can name a basic treatment target."
		}
	}
	return ""
}
