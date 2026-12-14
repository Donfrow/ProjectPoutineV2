// Package workflow defines the shared workflow catalog, structural validator,
// and effect-free local preview.
package workflow

import (
	"slices"
	"strings"
)

type NodeType struct {
	Kind             string   `json:"kind"`
	Name             string   `json:"name"`
	Contexts         []string `json:"contexts"`
	RequiredExits    []string `json:"requiredExits,omitempty"`
	OptionalExits    []string `json:"optionalExits,omitempty"`
	DynamicExit      string   `json:"dynamicExit,omitempty"`
	Terminal         bool     `json:"terminal,omitempty"`
	PreviewAvailable bool     `json:"previewAvailable"`
}

type TreatmentType struct {
	Kind         string   `json:"kind"`
	Name         string   `json:"name"`
	MenuOutcomes []string `json:"menuOutcomes,omitempty"`
	TargetNeeded bool     `json:"targetNeeded,omitempty"`
}

type CatalogDocument struct {
	Version               string          `json:"version"`
	Contexts              []string        `json:"contexts"`
	Nodes                 []NodeType      `json:"nodes"`
	BasicTreatment        []TreatmentType `json:"basicTreatment"`
	BasicTreatmentChannel string          `json:"basicTreatmentChannel"`
}

var contexts = []string{
	"voice/standard", "digital/standard", "voice/inQueue", "digital/inQueue",
	"digital/callbackAlert", "digital/postInteraction", "voice/survey",
	"voice/button", "digital/button",
}

// The published vocabulary and exits come from Appendix C. Role restrictions
// include Appendix G WEB-9, which rules out Web Request in a survey.
var nodeTypes = []NodeType{
	{Kind: "start", Name: "Initiator (Start)", RequiredExits: []string{"next"}, PreviewAvailable: true},
	continuation("audio", "Audio"),
	continuation("musicOnHold", "Music on Hold"),
	{Kind: "menu", Name: "Menu", OptionalExits: []string{"next", "noInput", "error"}, DynamicExit: "digit"},
	{Kind: "collectDigits", Name: "Collect Digits", RequiredExits: []string{"next"}, OptionalExits: []string{"timeout", "error"}},
	{Kind: "voicemail", Name: "Voicemail", OptionalExits: []string{"next", "failure", "error"}, Terminal: true},
	continuation("replyMessage", "Reply Message"),
	continuation("queueInfo", "Queue Info"),
	continuation("queueStats", "Queue Stats"),
	{Kind: "webRequest", Name: "Web Request", RequiredExits: []string{"normal"}, OptionalExits: []string{"error"}, DynamicExit: "status"},
	{Kind: "dataTable", Name: "Data Table", RequiredExits: []string{"found"}, OptionalExits: []string{"noMatch", "several", "error"}},
	{Kind: "schedule", Name: "Schedule", RequiredExits: []string{"otherwise"}, OptionalExits: []string{"open", "closed", "holiday", "event", "manualOverride", "closingSoon", "evaluationError", "error"}, PreviewAvailable: true},
	{Kind: "callback", Name: "Callback", OptionalExits: []string{"next", "failure", "error"}, Terminal: true},
	{Kind: "enqueue", Name: "Enqueue", Terminal: true, OptionalExits: []string{"error"}, PreviewAvailable: true},
	terminal("transferToAgent", "Transfer to Agent"),
	terminal("subWorkflow", "Sub-Workflow"),
	{Kind: "disconnect", Name: "Disconnect", Terminal: true, PreviewAvailable: true},
	{Kind: "condition", Name: "Condition", RequiredExits: []string{"otherwise"}, OptionalExits: []string{"error"}, DynamicExit: "branch", PreviewAvailable: true},
	{Kind: "setVariable", Name: "Set Variable", RequiredExits: []string{"next"}, OptionalExits: []string{"error"}, PreviewAvailable: true},
	continuation("attributes", "Attributes"),
	continuation("list", "List"),
	{Kind: "logEntry", Name: "Log Entry", RequiredExits: []string{"next"}},
	continuation("timeZoneDifference", "Time Zone Difference"),
	{Kind: "widgetNotification", Name: "Widget Notification", RequiredExits: []string{"next"}},
}

var basicTreatment = []TreatmentType{
	{Kind: "message", Name: "Message"},
	{Kind: "menu", Name: "Menu", MenuOutcomes: []string{"disconnect", "queueCallback", "voicemail"}},
	{Kind: "musicOnHold", Name: "Music on hold"},
	{Kind: "queuePosition", Name: "Queue position"},
	{Kind: "goTo", Name: "Go to", TargetNeeded: true},
}

func continuation(kind, name string) NodeType {
	return NodeType{Kind: kind, Name: name, RequiredExits: []string{"next"}, OptionalExits: []string{"error"}}
}

func terminal(kind, name string) NodeType {
	return NodeType{Kind: kind, Name: name, Terminal: true, OptionalExits: []string{"error"}}
}

func supports(kind, placement string) bool {
	if kind == "start" {
		return true
	}
	channel, role, _ := strings.Cut(placement, "/")
	switch kind {
	case "audio", "musicOnHold", "menu", "collectDigits", "voicemail":
		if channel != "voice" {
			return false
		}
	case "replyMessage":
		if channel != "digital" {
			return false
		}
	}
	switch role {
	case "callbackAlert":
		return slices.Contains([]string{"condition", "setVariable", "logEntry", "schedule", "queueInfo", "queueStats", "disconnect"}, kind)
	case "postInteraction", "button":
		if channel == "digital" {
			return (role == "button" && kind == "widgetNotification") ||
				slices.Contains([]string{"condition", "setVariable", "list", "logEntry", "schedule", "queueInfo", "queueStats", "dataTable", "webRequest", "disconnect"}, kind)
		}
		fallthrough
	case "survey":
		return !slices.Contains([]string{"enqueue", "callback", "voicemail", "transferToAgent", "webRequest"}, kind)
	default:
		return true
	}
}

// Catalog returns an independent copy so callers cannot alter validator rules.
func Catalog() CatalogDocument {
	doc := CatalogDocument{Version: "1", Contexts: slices.Clone(contexts), BasicTreatmentChannel: "voice"}
	for _, node := range nodeTypes {
		for _, placement := range contexts {
			if supports(node.Kind, placement) {
				node.Contexts = append(node.Contexts, placement)
			}
		}
		node.RequiredExits = slices.Clone(node.RequiredExits)
		node.OptionalExits = slices.Clone(node.OptionalExits)
		doc.Nodes = append(doc.Nodes, node)
	}
	for _, step := range basicTreatment {
		step.MenuOutcomes = slices.Clone(step.MenuOutcomes)
		doc.BasicTreatment = append(doc.BasicTreatment, step)
	}
	return doc
}
