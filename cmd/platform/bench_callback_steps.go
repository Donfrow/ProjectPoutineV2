package main

import "time"

type benchDelivery struct {
	State    string     `json:"state"`
	Revision int64      `json:"revision"`
	RankTime time.Time  `json:"enqueuedAt"`
	Outcome  string     `json:"lastAction"`
	Attempts int        `json:"customerFailures"`
	Faults   int        `json:"platformFailures"`
	Due      *time.Time `json:"resumeAt"`
}

func benchStationAction(a string) bool {
	switch a {
	case "pickup", "answer", "noanswer", "fault", "unknown", "connected", "unanswered", "end", "later", "complete":
		return true
	}
	return false
}

func (d benchDelivery) transition(action string) (string, int) {
	switch d.State {
	case "callback_offered":
		if action == "pickup" {
			return "callback_reserved", 0
		}
	case "callback_reserved":
		if d.Outcome == "unknown" {
			switch action {
			case "connected":
				return "callback_active", 0
			case "unanswered":
			default:
				return "", 0
			}
		} else if d.Outcome == "pickup" {
			switch action {
			case "answer":
				return "callback_active", 0
			case "unknown":
				return "callback_reserved", 0
			case "fault":
				if d.Faults >= 3 {
					return "callback_platform_exhausted", 0
				}
				return "callback_deferred", 3
			case "noanswer":
			default:
				return "", 0
			}
		} else {
			return "", 0
		}
		if d.Attempts >= 2 {
			return "callback_exhausted", 0
		}
		return "callback_deferred", 5
	case "callback_active":
		if action == "end" {
			return "callback_wrap_up", 0
		}
	case "callback_wrap_up":
		if action == "complete" {
			return "callback_completed", 0
		}
		if action == "later" && d.Attempts < 2 {
			return "callback_deferred", 5
		}
	}
	return "", 0
}
