// Package budgetguard is a Cloud Run function that enforces the monthly
// budget: when a budget notification reports spend at or above the budget,
// it stops every spot VM and sets a project metadata flag that makes
// `spot up` refuse to start one. The flag clears in the next period.
package budgetguard

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/GoogleCloudPlatform/functions-framework-go/functions"
	"google.golang.org/api/compute/v1"
)

const flagKey = "spot-budget-exceeded"

func init() {
	functions.HTTP("Guard", serve)
}

// pushRequest is the body of a Pub/Sub push delivery.
type pushRequest struct {
	Message struct {
		Data []byte `json:"data"`
	} `json:"message"`
}

// notification is the budget's Pub/Sub message body.
type notification struct {
	BudgetAmount      float64  `json:"budgetAmount"`
	CostAmount        *float64 `json:"costAmount"`
	CostIntervalStart string   `json:"costIntervalStart"`
}

// valid rejects messages that are not budget notifications: missing fields
// would decode to zero and look like spend at the budget.
func (n notification) valid() bool {
	_, err := time.Parse(time.RFC3339, n.CostIntervalStart)
	return err == nil && n.BudgetAmount > 0 && n.CostAmount != nil
}

type action struct {
	stop    bool
	setFlag *string // nil: leave the flag; "": remove it
}

// decide maps a notification and the current flag value to what to do.
func decide(n notification, flag string) action {
	// The flag holds the period it was set for, in UTC. A late notification
	// from an older period changes nothing.
	period, _ := time.Parse(time.RFC3339, n.CostIntervalStart)
	flagged, flagErr := time.Parse(time.RFC3339, flag)
	hasFlag := flag != "" && flagErr == nil
	if hasFlag && period.Before(flagged) {
		return action{}
	}
	if *n.CostAmount >= n.BudgetAmount {
		a := action{stop: true}
		if !hasFlag || !period.Equal(flagged) {
			a.setFlag = new(period.UTC().Format(time.RFC3339))
		}
		return a
	}
	if flag != "" && (!hasFlag || !period.Equal(flagged)) {
		return action{setFlag: new("")}
	}
	return action{}
}

// serve answers a Pub/Sub push; a non-2xx status makes Pub/Sub retry.
func serve(w http.ResponseWriter, r *http.Request) {
	if err := guard(r.Context(), r); err != nil {
		log.Print(err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func guard(ctx context.Context, r *http.Request) error {
	// An unreadable message is acknowledged: redelivery cannot fix it.
	var req pushRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		log.Printf("ignoring unreadable push request: %v", err)
		return nil
	}
	var n notification
	if err := json.Unmarshal(req.Message.Data, &n); err != nil || !n.valid() {
		// Acknowledge so Pub/Sub does not redeliver it.
		log.Printf("ignoring invalid notification %s", req.Message.Data)
		return nil
	}
	project := os.Getenv("PROJECT")
	svc, err := compute.NewService(ctx)
	if err != nil {
		return err
	}
	p, err := svc.Projects.Get(project).Context(ctx).Do()
	if err != nil {
		return err
	}
	md := p.CommonInstanceMetadata
	if md == nil {
		md = &compute.Metadata{}
	}
	var flag string
	for _, it := range md.Items {
		if it.Key == flagKey && it.Value != nil {
			flag = *it.Value
		}
	}
	act := decide(n, flag)
	log.Printf("cost %.2f of budget %.2f since %s, flag %q: stop=%v", *n.CostAmount, n.BudgetAmount, n.CostIntervalStart, flag, act.stop)
	// Stopping comes first: it is what protects the budget.
	if act.stop {
		if err := stopAll(ctx, svc, project); err != nil {
			return err
		}
	}
	if act.setFlag != nil {
		var items []*compute.MetadataItems
		for _, it := range md.Items {
			if it.Key != flagKey {
				items = append(items, it)
			}
		}
		if *act.setFlag != "" {
			items = append(items, &compute.MetadataItems{Key: flagKey, Value: act.setFlag})
		}
		op, err := svc.Projects.SetCommonInstanceMetadata(project, &compute.Metadata{Fingerprint: md.Fingerprint, Items: items}).Context(ctx).Do()
		for err == nil && op.Status != "DONE" {
			op, err = svc.GlobalOperations.Wait(project, op.Name).Context(ctx).Do()
		}
		if err = opErr(op, err); err != nil {
			return fmt.Errorf("set flag: %w", err)
		}
		log.Printf("flag set to %q", *act.setFlag)
	}
	return nil
}

// stopAll stops every running VM labelled spot=vm.
func stopAll(ctx context.Context, svc *compute.Service, project string) error {
	return svc.Instances.AggregatedList(project).Filter(`labels.spot = "vm" AND status = "RUNNING"`).Pages(ctx, func(l *compute.InstanceAggregatedList) error {
		for _, scoped := range l.Items {
			for _, inst := range scoped.Instances {
				zone := lastSegment(inst.Zone)
				op, err := svc.Instances.Stop(project, zone, inst.Name).Context(ctx).Do()
				for err == nil && op.Status != "DONE" {
					op, err = svc.ZoneOperations.Wait(project, zone, op.Name).Context(ctx).Do()
				}
				// A failed stop returns an error, so Pub/Sub redelivers and the
				// stop is tried again.
				if err = opErr(op, err); err != nil {
					return fmt.Errorf("stop %s: %w", inst.Name, err)
				}
				log.Printf("stopped %s in %s", inst.Name, zone)
			}
		}
		return nil
	})
}

// opErr is err, or the error of an operation that finished with one.
func opErr(op *compute.Operation, err error) error {
	if err != nil {
		return err
	}
	if op.Error != nil && len(op.Error.Errors) > 0 {
		return fmt.Errorf("%s: %s", op.Error.Errors[0].Code, op.Error.Errors[0].Message)
	}
	return nil
}

func lastSegment(url string) string {
	for i := len(url) - 1; i >= 0; i-- {
		if url[i] == '/' {
			return url[i+1:]
		}
	}
	return url
}
