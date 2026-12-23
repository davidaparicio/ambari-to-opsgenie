package internal

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/davidaparicio/ambari-to-opsgenie/api/types"
	"github.com/davidaparicio/ambari-to-opsgenie/util"
	"github.com/opsgenie/opsgenie-go-sdk-v2/alert"
)

// Ambari alert states.
const (
	StateOK       = "OK"
	StateWarning  = "WARNING"
	StateCritical = "CRITICAL"
	StateUnknown  = "UNKNOWN"
)

// alertTag marks the alerts created by this tool, to find them again after a restart.
const alertTag = "ambari"

// statusAlreadyClosed is the Opsgenie answer when closing a closed alert.
const statusAlreadyClosed = "Alert is already closed."

var ErrOperationNotPermit = errors.New("can't create an Opsgenie alert for OK status")
var ErrOperationUnknown = errors.New("can't create an Opsgenie alert for an unknown status")

// ErrRequestRejected means that Opsgenie accepted a request, then failed to process it.
var ErrRequestRejected = errors.New("request rejected by Opsgenie")

// alertRef identifies an Opsgenie alert, by its ID or by its alias.
type alertRef struct {
	kind  alert.AlertIdentifier
	value string
}

// checkStatus waits until Opsgenie has processed an asynchronous request.
// The SDK returns a nil status with an error, so the error must be read first.
func checkStatus(ctx context.Context, result *alert.AsyncAlertResult) (*alert.RequestStatusResult, error) {
	status, err := result.RetrieveStatus(ctx)
	if err != nil {
		return nil, fmt.Errorf("retrieving the request status: %w", err)
	}
	if !status.IsSuccess {
		return status, fmt.Errorf("%w: %s", ErrRequestRejected, status.Status)
	}
	return status, nil
}

// priorityFor maps an Ambari state to an Opsgenie priority.
func priorityFor(state string) (alert.Priority, error) {
	switch state {
	case StateCritical:
		return alert.P3, nil
	case StateUnknown:
		return alert.P4, nil
	case StateWarning:
		return alert.P5, nil
	case StateOK:
		return "", OperationNotPossibleError("OK to close")
	default:
		return "", OperationUnknownError(state)
	}
}

// CreateAlert creates an Opsgenie alert and returns its ID. Opsgenie deduplicates
// on the alias: if an open alert already has it, the ID of that alert is returned.
func CreateAlert(ctx context.Context, ambariAlert types.Alert, alias string, c *util.Config) (string, error) {
	priority, err := priorityFor(ambariAlert.State)
	if err != nil {
		return "", err
	}

	result, err := c.AlertClient.Create(ctx, &alert.CreateAlertRequest{
		Message:     ambariAlert.Label,
		Alias:       alias,
		Description: ambariAlert.Text,
		Tags:        []string{alertTag},
		Entity:      ambariAlert.ServiceName,
		Source:      ambariAlert.DostName,
		Priority:    priority,
		Details: map[string]string{
			"id":            strconv.Itoa(ambariAlert.Id),
			"ComponentName": ambariAlert.ComponentName,
			"ClusterName":   ambariAlert.ClusterName,
			"Scope":         ambariAlert.Scope,
		},
	})
	if err != nil {
		return "", err
	}

	status, err := checkStatus(ctx, result)
	if err != nil {
		return "", err
	}
	if status.AlertID == "" {
		return "", fmt.Errorf("%w: no alert ID returned", ErrRequestRejected)
	}
	return status.AlertID, nil
}

// CommentAlert adds a note to an Opsgenie alert.
func CommentAlert(ctx context.Context, ref alertRef, note string, c *util.Config) error {
	result, err := c.AlertClient.AddNote(ctx, &alert.AddNoteRequest{
		IdentifierType:  ref.kind,
		IdentifierValue: ref.value,
		Note:            note,
	})
	if err != nil {
		return err
	}
	_, err = checkStatus(ctx, result)
	return err
}

// PrioritizeAlert changes the priority of an Opsgenie alert.
func PrioritizeAlert(ctx context.Context, ref alertRef, priority alert.Priority, c *util.Config) error {
	result, err := c.AlertClient.UpdatePriority(ctx, &alert.UpdatePriorityRequest{
		IdentifierType:  ref.kind,
		IdentifierValue: ref.value,
		Priority:        priority,
	})
	if err != nil {
		return err
	}
	_, err = checkStatus(ctx, result)
	return err
}

// CloseAlert closes an Opsgenie alert. Closing an already closed alert is not an error.
func CloseAlert(ctx context.Context, ref alertRef, note string, c *util.Config) error {
	result, err := c.AlertClient.Close(ctx, &alert.CloseAlertRequest{
		IdentifierType:  ref.kind,
		IdentifierValue: ref.value,
		Note:            note,
	})
	if err != nil {
		return err
	}
	status, err := checkStatus(ctx, result)
	if status != nil && status.Status == statusAlreadyClosed {
		return nil
	}
	return err
}

func OperationNotPossibleError(op string) error {
	return fmt.Errorf("OperationNotPermit %w : %s", ErrOperationNotPermit, op)
}

func OperationUnknownError(op string) error {
	return fmt.Errorf("OperationUnknown %w : %s", ErrOperationUnknown, op)
}
