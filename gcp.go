package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

//go:embed vm/startup.sh
var startupScript string

const (
	dataDiskSuffix = "-data"
	firewallName   = "spot-allow-iap-ssh"
	natRouter      = "spot-nat"
	networkTag     = "spot-ssh"
	// IAP TCP forwarding connects from this range.
	iapRange = "35.235.240.0/20"
	// Set by the budget guard function when the monthly budget is spent.
	budgetFlag = "spot-budget-exceeded"
)

// gcloudToken borrows gcloud's credentials for the configured account, so
// spot needs no separate application-default login. The token and its real
// expiry are cached, because gcloud takes about a second per call.
type gcloudToken struct{ config, cache string }

type cachedToken struct {
	AccessToken string    `json:"access_token"`
	Expiry      time.Time `json:"token_expiry"`
}

func (g gcloudToken) Token() (*oauth2.Token, error) {
	var tok cachedToken
	if data, err := os.ReadFile(g.cache); err == nil && json.Unmarshal(data, &tok) == nil && time.Until(tok.Expiry) > 2*time.Minute {
		return &oauth2.Token{AccessToken: tok.AccessToken, Expiry: tok.Expiry}, nil
	}
	out, err := exec.Command("gcloud", "--configuration="+g.config, "config", "config-helper", "--format=json", "--force-auth-refresh").Output()
	if err != nil {
		return nil, fmt.Errorf("gcloud config config-helper: %w", err)
	}
	var helper struct {
		Credential cachedToken `json:"credential"`
	}
	if err := json.Unmarshal(out, &helper); err != nil {
		return nil, fmt.Errorf("gcloud config config-helper: %w", err)
	}
	tok = helper.Credential
	if data, err := json.Marshal(tok); err == nil {
		_ = os.WriteFile(g.cache, data, 0o600)
	}
	return &oauth2.Token{AccessToken: tok.AccessToken, Expiry: tok.Expiry}, nil
}

func newCompute(ctx context.Context, cfg Config, dir string) (*compute.Service, error) {
	ts := oauth2.ReuseTokenSource(nil, gcloudToken{config: cfg.GcloudConfig, cache: filepath.Join(dir, "token-"+cfg.GcloudConfig)})
	return compute.NewService(ctx, option.WithTokenSource(ts))
}

func isNotFound(err error) bool {
	gerr, ok := errors.AsType[*googleapi.Error](err)
	return ok && gerr.Code == http.StatusNotFound
}

func (a *App) instance(ctx context.Context) (*compute.Instance, error) {
	inst, err := a.gce.Instances.Get(a.cfg.Project, a.cfg.Zone, a.cfg.Name).Context(ctx).Do()
	if isNotFound(err) {
		return nil, nil
	}
	return inst, err
}

func (a *App) waitZoneOp(ctx context.Context, op *compute.Operation) error {
	for op.Status != "DONE" {
		var err error
		op, err = a.gce.ZoneOperations.Wait(a.cfg.Project, a.cfg.Zone, op.Name).Context(ctx).Do()
		if err != nil {
			return err
		}
	}
	return opError(op)
}

func (a *App) waitGlobalOp(ctx context.Context, op *compute.Operation) error {
	for op.Status != "DONE" {
		var err error
		op, err = a.gce.GlobalOperations.Wait(a.cfg.Project, op.Name).Context(ctx).Do()
		if err != nil {
			return err
		}
	}
	return opError(op)
}

func (a *App) waitRegionOp(ctx context.Context, region string, op *compute.Operation) error {
	for op.Status != "DONE" {
		var err error
		op, err = a.gce.RegionOperations.Wait(a.cfg.Project, region, op.Name).Context(ctx).Do()
		if err != nil {
			return err
		}
	}
	return opError(op)
}

// ensureNAT gives the VM outbound internet access through Cloud NAT, so it
// needs no public IP and nothing can reach it from the internet, whatever
// the firewall says.
func (a *App) ensureNAT(ctx context.Context) error {
	region := a.cfg.Zone[:strings.LastIndex(a.cfg.Zone, "-")]
	router, err := a.gce.Routers.Get(a.cfg.Project, region, natRouter).Context(ctx).Do()
	if err == nil {
		if len(router.Nats) == 0 {
			return fmt.Errorf("router %s exists without a NAT; the VM would lose internet access", natRouter)
		}
		return nil
	}
	if !isNotFound(err) {
		return err
	}
	op, err := a.gce.Routers.Insert(a.cfg.Project, region, &compute.Router{
		Name:    natRouter,
		Network: "global/networks/default",
		Nats: []*compute.RouterNat{{
			Name:                          natRouter,
			NatIpAllocateOption:           "AUTO_ONLY",
			SourceSubnetworkIpRangesToNat: "ALL_SUBNETWORKS_ALL_IP_RANGES",
		}},
	}).Context(ctx).Do()
	if err != nil {
		return err
	}
	return a.waitRegionOp(ctx, region, op)
}

// dropPublicIP removes the public IP of a VM created with one.
// It also checks the NAT on every connect: without it a private VM has no
// internet access.
func (a *App) dropPublicIP(ctx context.Context, inst *compute.Instance) error {
	if err := a.ensureNAT(ctx); err != nil {
		return err
	}
	for _, nic := range inst.NetworkInterfaces {
		if len(nic.AccessConfigs) > 0 && !strings.HasSuffix(nic.Network, "/networks/default") {
			return fmt.Errorf("the VM is on network %s; spot's NAT covers only the default network", nic.Network)
		}
		for _, ac := range nic.AccessConfigs {
			op, err := a.gce.Instances.DeleteAccessConfig(a.cfg.Project, a.cfg.Zone, inst.Name, ac.Name, nic.Name).Context(ctx).Do()
			if err != nil {
				return err
			}
			if err := a.waitZoneOp(ctx, op); err != nil {
				return err
			}
		}
	}
	return nil
}

func opError(op *compute.Operation) error {
	if op.Error == nil {
		return nil
	}
	var msgs []string
	for _, e := range op.Error.Errors {
		msgs = append(msgs, e.Code+": "+e.Message)
	}
	return errors.New(strings.Join(msgs, "; "))
}

// budgetExceeded reports the project metadata flag the budget guard sets.
func (a *App) budgetExceeded(ctx context.Context) (string, error) {
	p, err := a.gce.Projects.Get(a.cfg.Project).Context(ctx).Do()
	if err != nil {
		return "", err
	}
	if p.CommonInstanceMetadata != nil {
		for _, it := range p.CommonInstanceMetadata.Items {
			if it.Key == budgetFlag && it.Value != nil {
				return *it.Value, nil
			}
		}
	}
	return "", nil
}

// ensureFirewall allows SSH only through IAP and nothing else: the default
// network's rules that open SSH, RDP and ICMP to the internet and every
// port inside the network are removed.
func (a *App) ensureFirewall(ctx context.Context) error {
	for _, name := range []string{"default-allow-ssh", "default-allow-rdp", "default-allow-icmp", "default-allow-internal"} {
		op, err := a.gce.Firewalls.Delete(a.cfg.Project, name).Context(ctx).Do()
		if isNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		if err := a.waitGlobalOp(ctx, op); err != nil {
			return err
		}
	}
	_, err := a.gce.Firewalls.Get(a.cfg.Project, firewallName).Context(ctx).Do()
	if !isNotFound(err) {
		return err
	}
	op, err := a.gce.Firewalls.Insert(a.cfg.Project, &compute.Firewall{
		Name:         firewallName,
		Network:      "global/networks/default",
		Direction:    "INGRESS",
		SourceRanges: []string{iapRange},
		TargetTags:   []string{networkTag},
		Allowed:      []*compute.FirewallAllowed{{IPProtocol: "tcp", Ports: []string{"22"}}},
	}).Context(ctx).Do()
	if err != nil {
		return err
	}
	return a.waitGlobalOp(ctx, op)
}

func (a *App) createInstance(ctx context.Context) error {
	if err := a.ensureNAT(ctx); err != nil {
		return fmt.Errorf("cloud NAT: %w", err)
	}
	if err := a.ensureFirewall(ctx); err != nil {
		return fmt.Errorf("firewall: %w", err)
	}
	zone := "zones/" + a.cfg.Zone
	diskType := zone + "/diskTypes/" + a.cfg.DiskType
	dataName := a.cfg.Name + dataDiskSuffix
	data := &compute.AttachedDisk{DeviceName: "data", AutoDelete: false}
	if _, err := a.gce.Disks.Get(a.cfg.Project, a.cfg.Zone, dataName).Context(ctx).Do(); err == nil {
		data.Source = zone + "/disks/" + dataName
	} else if isNotFound(err) {
		data.InitializeParams = &compute.AttachedDiskInitializeParams{DiskName: dataName, DiskSizeGb: a.cfg.DataGB, DiskType: diskType}
	} else {
		return err
	}
	meta, err := a.managedMetadata()
	if err != nil {
		return err
	}
	var items []*compute.MetadataItems
	for _, k := range slices.Sorted(maps.Keys(meta)) {
		items = append(items, &compute.MetadataItems{Key: k, Value: new(meta[k])})
	}
	op, err := a.gce.Instances.Insert(a.cfg.Project, a.cfg.Zone, &compute.Instance{
		Name:        a.cfg.Name,
		MachineType: zone + "/machineTypes/" + a.cfg.Machine,
		Labels:      map[string]string{"spot": "vm"},
		Tags:        &compute.Tags{Items: []string{networkTag}},
		Scheduling: &compute.Scheduling{
			ProvisioningModel:         "SPOT",
			InstanceTerminationAction: "STOP",
			AutomaticRestart:          new(false),
			OnHostMaintenance:         "TERMINATE",
		},
		Disks: []*compute.AttachedDisk{
			{
				Boot: true, AutoDelete: true,
				InitializeParams: &compute.AttachedDiskInitializeParams{
					SourceImage: "projects/ubuntu-os-cloud/global/images/family/ubuntu-2404-lts-amd64",
					DiskSizeGb:  a.cfg.BootGB,
					DiskType:    diskType,
				},
			},
			data,
		},
		NetworkInterfaces: []*compute.NetworkInterface{{
			Network: "global/networks/default",
			NicType: "GVNIC",
			// No public IP: outbound traffic goes through Cloud NAT, inbound only through IAP.
		}},
		Metadata: &compute.Metadata{Items: items},
	}).Context(ctx).Do()
	if err != nil {
		return err
	}
	return a.waitZoneOp(ctx, op)
}

// startInstance retries while the zone has no spot capacity.
func (a *App) startInstance(ctx context.Context, suspended bool) error {
	deadline := time.Now().Add(20 * time.Minute)
	for {
		var op *compute.Operation
		var err error
		if suspended {
			op, err = a.gce.Instances.Resume(a.cfg.Project, a.cfg.Zone, a.cfg.Name).Context(ctx).Do()
		} else {
			op, err = a.gce.Instances.Start(a.cfg.Project, a.cfg.Zone, a.cfg.Name).Context(ctx).Do()
		}
		if err == nil {
			err = a.waitZoneOp(ctx, op)
		}
		if err == nil || !isCapacityError(err) || time.Now().After(deadline) {
			return err
		}
		a.say("no spot capacity in %s right now, retrying in 30s (%v)", a.cfg.Zone, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(30 * time.Second):
		}
	}
}

func isCapacityError(err error) bool {
	s := err.Error()
	return strings.Contains(s, "RESOURCE_POOL_EXHAUSTED") || strings.Contains(s, "does not have enough resources") ||
		strings.Contains(s, "STOCKOUT")
}
