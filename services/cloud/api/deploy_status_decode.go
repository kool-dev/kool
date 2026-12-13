package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// UnmarshalJSON decodes a deploy status. Progress and RunningCheck are
// extras: when Kool.dev Cloud sends them in a shape this CLI does not read,
// they are left out (nil) rather than failing the whole status check.
func (r *DeployStatusResponse) UnmarshalJSON(raw []byte) error {
	type plain DeployStatusResponse

	wire := struct {
		*plain
		Progress     json.RawMessage `json:"progress"`
		RunningCheck json.RawMessage `json:"running_check"`
	}{plain: (*plain)(r)}

	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}

	r.Progress, r.RunningCheck = nil, nil

	if isJSONValue(wire.Progress) {
		progress := &DeployProgress{}
		if json.Unmarshal(wire.Progress, progress) == nil {
			r.Progress = progress
		}
	}

	if isJSONValue(wire.RunningCheck) {
		check := &DeployRunningCheck{}
		if json.Unmarshal(wire.RunningCheck, check) == nil {
			r.RunningCheck = check
		}
	}

	return nil
}

// UnmarshalJSON decodes the progress of a deploy, taking numbers sent as
// floats or strings, pods sent as an empty list, and leaving out a stall
// it cannot read
func (p *DeployProgress) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Step               string          `json:"step"`
		StepLabel          string          `json:"step_label"`
		ElapsedSeconds     flexInt         `json:"elapsed_seconds"`
		StepElapsedSeconds flexInt         `json:"step_elapsed_seconds"`
		ExpectedSeconds    *flexInt        `json:"expected_seconds"`
		State              string          `json:"state"`
		Pods               json.RawMessage `json:"pods"`
		Stall              json.RawMessage `json:"stall"`
		DeadlineAt         string          `json:"deadline_at"`
	}

	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}

	*p = DeployProgress{
		Step:               wire.Step,
		StepLabel:          wire.StepLabel,
		ElapsedSeconds:     int(wire.ElapsedSeconds),
		StepElapsedSeconds: int(wire.StepElapsedSeconds),
		State:              wire.State,
		Pods:               decodePods(wire.Pods),
		DeadlineAt:         wire.DeadlineAt,
	}

	if wire.ExpectedSeconds != nil {
		expected := int(*wire.ExpectedSeconds)
		p.ExpectedSeconds = &expected
	}

	if isJSONValue(wire.Stall) {
		stall := &DeployStall{}
		if json.Unmarshal(wire.Stall, stall) == nil {
			p.Stall = stall
		}
	}

	return nil
}

// decodePods reads the pods of each service; an empty list (an empty
// object as PHP encodes it), null or a service it cannot read count as
// nothing known
func decodePods(raw json.RawMessage) map[string]DeployServicePods {
	pods := map[string]DeployServicePods{}

	var services map[string]json.RawMessage
	if !isJSONValue(raw) || json.Unmarshal(raw, &services) != nil {
		return pods
	}

	for name, rawPods := range services {
		var wire struct {
			Ready      flexInt `json:"ready"`
			Desired    flexInt `json:"desired"`
			ObservedAt string  `json:"observed_at"`
		}

		if json.Unmarshal(rawPods, &wire) == nil {
			pods[name] = DeployServicePods{Ready: int(wire.Ready), Desired: int(wire.Desired), ObservedAt: wire.ObservedAt}
		}
	}

	return pods
}

// UnmarshalJSON decodes a stall, taking numbers sent as floats or strings,
// byoc sent as a number, and leaving out an action it cannot read
func (s *DeployStall) UnmarshalJSON(raw []byte) error {
	type plain DeployStall

	wire := struct {
		*plain
		Seconds flexInt         `json:"seconds"`
		BYOC    flexBool        `json:"byoc"`
		Action  json.RawMessage `json:"action"`
	}{plain: (*plain)(s)}

	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}

	s.Seconds, s.BYOC, s.Action = int(wire.Seconds), bool(wire.BYOC), nil

	if isJSONValue(wire.Action) {
		action := &DeployStallAction{}
		if json.Unmarshal(wire.Action, action) == nil {
			s.Action = action
		}
	}

	return nil
}

// isJSONValue tells whether raw holds a value other than null
func isJSONValue(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null"))
}

// flexInt is a whole number sent as an integer, a float (120.0) or a
// string ("120"); null is 0
type flexInt int

func (n *flexInt) UnmarshalJSON(raw []byte) error {
	text := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if text == "" || text == "null" {
		*n = 0
		return nil
	}

	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Errorf("not a number: %s", raw)
	}

	*n = flexInt(math.Round(value))
	return nil
}

// flexBool is a boolean sent as true/false, a number (0 is false) or a
// string ("1", "true"); null is false
type flexBool bool

func (b *flexBool) UnmarshalJSON(raw []byte) error {
	text := strings.ToLower(strings.Trim(strings.TrimSpace(string(raw)), `"`))

	switch text {
	case "true":
		*b = true
	case "false", "", "null":
		*b = false
	default:
		value, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return fmt.Errorf("not a boolean: %s", raw)
		}
		*b = value != 0
	}

	return nil
}
