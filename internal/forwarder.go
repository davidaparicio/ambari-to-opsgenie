package internal

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/davidaparicio/ambari-to-opsgenie/api/types"
	"github.com/davidaparicio/ambari-to-opsgenie/util"
	"github.com/opsgenie/opsgenie-go-sdk-v2/alert"
)

const listPageSize = 100

// trackedAlert is what we know of the Opsgenie alert of an Ambari alert.
type trackedAlert struct {
	// opsgenieID is empty while the creation is not confirmed: the alert
	// may exist in Opsgenie, but only its alias is known.
	opsgenieID string
	// priority is the last one that we set, so a change made by a human in
	// Opsgenie is kept until the Ambari state changes.
	priority alert.Priority
	// state and text are the last ones sent. They are empty for an alert
	// recovered from Opsgenie after a restart.
	state, text string
}

// Forwarder keeps the Opsgenie alerts in line with the Ambari ones.
// It is not safe for concurrent use.
type Forwarder struct {
	c           *util.Config
	health      *Health
	aliasPrefix string
	alerts      map[int]*trackedAlert
	recovered   bool
}

// NewForwarder creates a Forwarder for the cluster in the configured Ambari URL.
func NewForwarder(c *util.Config, health *Health) (*Forwarder, error) {
	u, err := url.Parse(c.V.GetString("ambari.url_unencrypted"))
	if err != nil {
		return nil, fmt.Errorf("parsing the Ambari URL: %w", err)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("the Ambari URL %q has no host", u.Redacted())
	}
	// The alias is used as a path segment by the Opsgenie API: no slash allowed
	source := strings.ReplaceAll(u.Host+strings.TrimRight(u.Path, "/"), "/", "_")
	return &Forwarder{
		c:           c,
		health:      health,
		aliasPrefix: source + "_",
		alerts:      make(map[int]*trackedAlert),
	}, nil
}

// Poll reads the Ambari alerts once, and forwards the differences to Opsgenie.
// Whatever fails is retried by the next call. Once ctx is done, the current alert
// is finished and the others are left: a restart recovers them from Opsgenie.
func (f *Forwarder) Poll(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	items, err := GetAmbariAlert(ctx, f.c)
	if ctx.Err() != nil {
		return
	}
	f.health.Record(err)
	if err != nil {
		f.c.L.WithError(err).Error("Fail to get Alert")
		return
	}

	if !f.recovered {
		if err := f.recover(ctx); err != nil {
			// Forwarding matters more: the aliases avoid the duplicates meanwhile
			f.c.L.WithError(err).Error("Fail to list the open Opsgenie alerts")
		} else {
			f.recovered = true
		}
	}

	reported := make(map[int]bool, len(items))
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		reported[item.Alert.Id] = true
		if err := f.forward(ctx, item.Alert); err != nil {
			f.c.L.WithError(err).WithField("id", item.Alert.Id).Error("Fail to forward Alert")
		}
	}

	for id := range f.alerts {
		if ctx.Err() != nil {
			return
		}
		if reported[id] {
			continue
		}
		if err := f.close(ctx, id, "No longer reported by Ambari (removed or in maintenance)"); err != nil {
			f.c.L.WithError(err).WithField("id", id).Error("Fail to close Alert")
		}
	}
}

func (f *Forwarder) forward(ctx context.Context, a types.Alert) error {
	tracked := f.alerts[a.Id]

	if a.State == StateOK {
		if tracked == nil {
			return nil
		}
		return f.close(ctx, a.Id, noteFor(a))
	}

	priority, err := priorityFor(a.State)
	if err != nil {
		return err
	}

	if tracked == nil {
		tracked = &trackedAlert{priority: priority, state: a.State, text: a.Text}
		f.alerts[a.Id] = tracked
	}

	if tracked.opsgenieID == "" {
		tracked.opsgenieID, err = CreateAlert(ctx, a, f.alias(a.Id), f.c)
		if err != nil {
			return fmt.Errorf("creating: %w", err)
		}
		// No return: a previous attempt may have created the alert with
		// another state, and Opsgenie doesn't update a duplicate.
	}
	ref := f.ref(a.Id)

	// UNKNOWN means that Ambari can't tell, not that the problem is less severe
	if a.State != StateUnknown && tracked.priority != priority {
		err := PrioritizeAlert(ctx, ref, priority, f.c)
		if err != nil {
			err = fmt.Errorf("changing the priority: %w", err)
			switch {
			case !errors.Is(err, ErrRequestRejected):
				return err
			case priority < tracked.priority:
				// The alert may have been closed by a human: an escalation is worth
				// a new one. If it is still open, the alias gives the same alert.
				tracked.opsgenieID = ""
				return err
			}
			f.c.L.WithError(err).WithField("id", a.Id).Warn("Lower priority not applied")
		}
		tracked.priority = priority
	}

	changed := tracked.state != a.State || tracked.text != a.Text
	if changed && tracked.state != "" {
		err := CommentAlert(ctx, ref, noteFor(a), f.c)
		if err != nil && !errors.Is(err, ErrRequestRejected) {
			return fmt.Errorf("commenting: %w", err)
		}
		if err != nil {
			// Not retried: the same note would be rejected at each poll
			f.c.L.WithError(err).WithField("id", a.Id).Warn("Note not added")
		}
	}
	tracked.state, tracked.text = a.State, a.Text
	return nil
}

func (f *Forwarder) close(ctx context.Context, id int, note string) error {
	err := CloseAlert(ctx, f.ref(id), note, f.c)
	if err != nil {
		// If the creation was never confirmed, a rejection means that there is nothing to close
		if f.alerts[id].opsgenieID != "" || !errors.Is(err, ErrRequestRejected) {
			return fmt.Errorf("closing: %w", err)
		}
	}
	delete(f.alerts, id)
	return nil
}

// recover finds the open alerts created before a restart.
func (f *Forwarder) recover(ctx context.Context) error {
	for offset := 0; ; offset += listPageSize {
		page, err := f.c.AlertClient.List(ctx, &alert.ListAlertRequest{
			Query:  "status: open AND tag: " + alertTag,
			Limit:  listPageSize,
			Offset: offset,
		})
		if err != nil {
			return err
		}
		for _, a := range page.Alerts {
			id, ok := f.ambariID(a.Alias)
			if !ok {
				continue // from another cluster or another tool
			}
			if _, known := f.alerts[id]; !known {
				f.alerts[id] = &trackedAlert{opsgenieID: a.Id, priority: a.Priority}
			}
		}
		if len(page.Alerts) < listPageSize {
			return nil
		}
	}
}

func (f *Forwarder) alias(id int) string {
	return f.aliasPrefix + strconv.Itoa(id)
}

func (f *Forwarder) ambariID(alias string) (int, bool) {
	suffix, ok := strings.CutPrefix(alias, f.aliasPrefix)
	if !ok {
		return 0, false
	}
	id, err := strconv.Atoi(suffix)
	return id, err == nil
}

func (f *Forwarder) ref(id int) alertRef {
	if opsgenieID := f.alerts[id].opsgenieID; opsgenieID != "" {
		return alertRef{alert.ALERTID, opsgenieID}
	}
	return alertRef{alert.ALIAS, f.alias(id)}
}

func noteFor(a types.Alert) string {
	return a.State + ": " + a.Text
}
