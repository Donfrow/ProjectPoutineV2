package workflow

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const (
	minutesPerDay        = 24 * 60
	maxScheduleIntervals = 56
)

var (
	scheduleZoneName  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z][A-Za-z0-9_+-]*)+$`)
	scheduleClock     = regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`)
	scheduleTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T(?:[01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](?:\.[0-9]{1,9})?(?:Z|[+-](?:[01][0-9]|2[0-3]):[0-5][0-9])$`)
)

type weeklyScheduleConfig struct {
	Mode            string                   `json:"mode"`
	Zone            string                   `json:"zone"`
	CheckAtVariable string                   `json:"checkAtVariable"`
	Intervals       []scheduleIntervalConfig `json:"intervals"`
}

type scheduleIntervalConfig struct {
	Day   int    `json:"day"`
	Start string `json:"start"`
	End   string `json:"end"`
}

type weeklySchedule struct {
	zone            *time.Location
	checkAtVariable string
	intervals       []scheduleInterval
}

type scheduleInterval struct{ day, start, end int }

func parseWeeklySchedule(node Node) (weeklySchedule, string, bool) {
	// Probe just the exact marker first so other Schedule draft forms retain
	// their runtime-required preview classification.
	var fields map[string]json.RawMessage
	var mode string
	if json.Unmarshal(node.Config, &fields) != nil || json.Unmarshal(fields["mode"], &mode) != nil || mode != "weekly" {
		return weeklySchedule{}, "", false
	}
	var config weeklyScheduleConfig
	if !wirejson.Decode(node.Config, &config) || !writableVariable(config.CheckAtVariable) || config.Intervals == nil || len(config.Intervals) > maxScheduleIntervals {
		return weeklySchedule{}, "Specify a synthetic timestamp variable and up to 56 weekly intervals.", true
	}
	if len(config.Zone) > 255 || (config.Zone != "UTC" && !scheduleZoneName.MatchString(config.Zone)) {
		return weeklySchedule{}, "Specify an IANA time zone or UTC for Schedule.", true
	}
	zone, err := time.LoadLocation(config.Zone)
	if err != nil {
		return weeklySchedule{}, "Specify an IANA time zone or UTC for Schedule.", true
	}
	schedule := weeklySchedule{zone: zone, checkAtVariable: config.CheckAtVariable}
	for _, interval := range config.Intervals {
		start, startOK := scheduleMinute(interval.Start, false)
		end, endOK := scheduleMinute(interval.End, true)
		if interval.Day < 1 || interval.Day > 7 || !startOK || !endOK {
			return weeklySchedule{}, "Use ISO weekdays and HH:MM times. Only an end time may be 24:00.", true
		}
		schedule.intervals = append(schedule.intervals, scheduleInterval{interval.Day, start, end})
	}
	return schedule, "", true
}

func scheduleMinute(clock string, end bool) (int, bool) {
	if end && clock == "24:00" {
		return minutesPerDay, true
	}
	if !scheduleClock.MatchString(clock) {
		return 0, false
	}
	hour, _ := strconv.Atoi(clock[:2])
	minute, _ := strconv.Atoi(clock[3:])
	return hour*60 + minute, true
}

func chooseScheduleExit(node Node, variables map[string]any, voiceReceivedAt *time.Time) (string, string, bool) {
	schedule, problem, supported := parseWeeklySchedule(node)
	if !supported || problem != "" {
		return "", problem, supported
	}
	var instant time.Time
	if voiceReceivedAt != nil {
		if voiceReceivedAt.IsZero() {
			return "", "Schedule requires the trusted voice intake time.", true
		}
		instant = *voiceReceivedAt
	} else {
		const badTimestamp = "Schedule requires a valid RFC3339 timestamp with an explicit UTC offset."
		value, ok := variables[schedule.checkAtVariable].(string)
		if !ok || !scheduleTimestamp.MatchString(value) || strings.HasSuffix(value, "-00:00") {
			return "", badTimestamp, true
		}
		var err error
		instant, err = time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return "", badTimestamp, true
		}
	}
	exit := "closed"
	if schedule.open(instant) {
		exit = "open"
	}
	if node.Exits[exit] == "" {
		exit = "otherwise"
	}
	return exit, "", true
}

func (schedule weeklySchedule) open(instant time.Time) bool {
	local := instant.In(schedule.zone)
	day := (int(local.Weekday())+6)%7 + 1
	previousDay := (day+5)%7 + 1
	minute := local.Hour()*60 + local.Minute()
	for _, interval := range schedule.intervals {
		if interval.end > interval.start {
			if interval.day == day && minute >= interval.start && minute < interval.end {
				return true
			}
			continue
		}
		// Overnight and 24-hour intervals include the next day's local tail.
		if (interval.day == day && minute >= interval.start) || (interval.day == previousDay && minute < interval.end) {
			return true
		}
	}
	return false
}
