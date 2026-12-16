/*
Copyright 2023-2026 IONOS Cloud.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package goproxmox implements a client for Proxmox resource lifecycle management.
package goproxmox

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/go-logr/logr"
	"github.com/luthermonson/go-proxmox"
	"github.com/pkg/errors"
	"sigs.k8s.io/controller-runtime/pkg/log"

	infrav1 "github.com/ionos-cloud/cluster-api-provider-proxmox/api/v1alpha2"
	capmox "github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/proxmox"
)

var _ capmox.Client = &APIClient{}

// ErrVMIDFree is returned if the VMID is free.
var ErrVMIDFree = errors.New("VMID is free")

// ErrVMNotListed is returned if no node of the cluster lists the VMID.
var ErrVMNotListed = errors.New("VMID is not listed on any node")

// ErrVMNotOnNode is returned when a VMID in use cannot be read on the node addressed.
var ErrVMNotOnNode = errors.New("VMID is in use but cannot be read on node")

// ErrVMStopping is returned when DeleteVM stopped a running VM instead of
// deleting it: Proxmox refuses to destroy a VM until its stop has finished.
var ErrVMStopping = errors.New("VM is being stopped before its deletion")

// APIClient Proxmox API client object.
type APIClient struct {
	*proxmox.Client
	logger logr.Logger
}

// NewAPIClient initializes a Proxmox API client. If the client is misconfigured, an error is returned.
func NewAPIClient(ctx context.Context, logger logr.Logger, baseURL string, options ...proxmox.Option) (*APIClient, error) {
	proxmoxAPIURL, err := url.JoinPath(baseURL, "api2", "json")
	if err != nil {
		return nil, fmt.Errorf("invalid proxmox base URL %q: %w", baseURL, err)
	}

	options = append(options, proxmox.WithLogger(capmox.Logger{}))
	upstreamClient := proxmox.NewClient(proxmoxAPIURL, options...)
	version, err := upstreamClient.Version(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to initialize proxmox api client: %w", err)
	}
	logger.Info("Proxmox client initialized")
	logger.Info("Proxmox server", "version", version.Release)

	return &APIClient{
		Client: upstreamClient,
		logger: logger,
	}, nil
}

// CloneVM clones a VM based on templateID and VMCloneRequest.
func (c *APIClient) CloneVM(ctx context.Context, templateID int, clone capmox.VMCloneRequest) (capmox.VMCloneResponse, error) {
	// get the node
	node := (&proxmox.Node{}).New(c.Client, clone.Node)
	if err := node.Status(ctx); err != nil {
		return capmox.VMCloneResponse{}, fmt.Errorf("cannot find node with name %s: %w", clone.Node, err)
	}

	// get the vm template
	vmTemplate, err := node.VirtualMachine(ctx, templateID)
	if err != nil {
		return capmox.VMCloneResponse{}, fmt.Errorf("unable to find vm template: %w", err)
	}

	vmOptions := proxmox.VirtualMachineCloneOptions{
		NewID:       clone.NewID,
		Description: clone.Description,
		Format:      clone.Format,
		Full:        proxmox.IntOrBool(clone.Full),
		Name:        clone.Name,
		Pool:        clone.Pool,
		SnapName:    clone.SnapName,
		Storage:     clone.Storage,
		Target:      clone.Target,
	}
	newID, task, err := vmTemplate.Clone(ctx, &vmOptions)
	if err != nil {
		return capmox.VMCloneResponse{}, fmt.Errorf("unable to create new vm: %w", err)
	}

	return capmox.VMCloneResponse{NewID: int64(newID), Task: task}, nil
}

// ConfigureVM updates a VMs settings.
func (c *APIClient) ConfigureVM(ctx context.Context, vm *proxmox.VirtualMachine, options ...capmox.VirtualMachineOption) (*proxmox.Task, error) {
	task, err := vm.Config(ctx, options...)
	if err != nil {
		return nil, fmt.Errorf("unable to configure vm: %w", err)
	}
	return task, nil
}

// GetVM returns a VM based on nodeName and vmID.
func (c *APIClient) GetVM(ctx context.Context, nodeName string, vmID int64) (*proxmox.VirtualMachine, error) {
	node := (&proxmox.Node{}).New(c.Client, nodeName)
	if err := node.Status(ctx); err != nil {
		return nil, fmt.Errorf("cannot find node with name %s: %w", nodeName, err)
	}

	vm, err := node.VirtualMachine(ctx, int(vmID))
	if err != nil {
		return nil, fmt.Errorf("cannot find vm with id %d: %w", vmID, err)
	}

	return vm, nil
}

// FindVMResource tries to find a VM by its ID on the whole cluster.
func (c *APIClient) FindVMResource(ctx context.Context, vmID uint64) (*proxmox.ClusterResource, error) {
	cluster, err := c.Cluster(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot get cluster status: %w", err)
	}

	vmResources, err := cluster.Resources(ctx, "vm")
	if err != nil {
		return nil, fmt.Errorf("could not list vm resources: %w", err)
	}

	for _, vm := range vmResources {
		if vm.VMID == vmID {
			return vm, nil
		}
	}

	return nil, fmt.Errorf("unable to find VM with ID %d on any of the nodes: %w", vmID, ErrVMNotListed)
}

// FindVMTemplateByTags tries to find a VMID by its tags across the whole cluster.
func (c *APIClient) FindVMTemplateByTags(ctx context.Context, templateTags []string, matchPolicy string) (string, int32, error) {
	logger := log.FromContext(ctx)

	cluster, err := c.Cluster(ctx)
	if err != nil {
		return "", -1, fmt.Errorf("cannot get cluster status: %w", err)
	}
	vmResources, err := cluster.Resources(ctx, "vm")
	if err != nil {
		return "", -1, fmt.Errorf("could not list vm resources: %w", err)
	}

	for i, tag := range templateTags {
		// Proxmox VM tags are always lowercase
		templateTags[i] = strings.ToLower(tag)
	}
	// compact templateTags because of collisions after lowercasing
	slices.Sort(templateTags)
	templateTags = slices.Compact(templateTags)

	var vmTemplate *proxmox.ClusterResource
	matches, bestDistance := 0, int(^uint(0)>>1)
NEXT_VM:
	for _, vm := range vmResources {
		if vm.Template == 0 || len(vm.Tags) == 0 {
			continue NEXT_VM
		}

		vmTagMap := make(map[string]string)
		for tag := range strings.SplitSeq(vm.Tags, ";") {
			vmTagMap[strings.ToLower(strings.TrimSpace(tag))] = ""
		}

		logger.V(4).Info("VM Template Tags", "Name", vm.Name, "Tags", maps.Values(vmTagMap))

		for _, tag := range templateTags {
			if _, exists := vmTagMap[tag]; !exists {
				continue NEXT_VM
			}
		}

		// distance is always >= 0 because all other cases already jump to NEXT_VM.
		distance := len(vmTagMap) - len(templateTags)
		switch infrav1.TemplateMatchPolicy(matchPolicy) {
		case infrav1.TemplateMatchPolicyExact:
			if distance != 0 {
				continue NEXT_VM
			}
		case infrav1.TemplateMatchPolicyBest:
			if distance > bestDistance {
				continue NEXT_VM
			}
			if distance < bestDistance {
				// a strictly better match invalidates all previous matches.
				bestDistance = distance
				matches = 0
			}
		}

		matches++
		vmTemplate = vm
	}

	if matches != 1 {
		return "", -1, fmt.Errorf("%w: found %d VM templates with tags %q", ErrTemplateNotFound, matches, strings.Join(templateTags, ";"))
	}

	return vmTemplate.Node, int32(vmTemplate.VMID), nil
}

// DeleteVM deletes a VM based on the nodeName and vmID.
func (c *APIClient) DeleteVM(ctx context.Context, nodeName string, vmID int64) (*proxmox.Task, error) {
	// A vmID can not be lower than 100.
	// If the provided vmID is lower (like -1 in issue #31), just error out without calling the API.
	if vmID < 100 {
		return nil, fmt.Errorf("vm with id %d does not exist", vmID)
	}

	node := (&proxmox.Node{}).New(c.Client, nodeName)
	if err := node.Status(ctx); err != nil {
		return nil, fmt.Errorf("cannot find node with name %s: %w", nodeName, err)
	}

	cluster, err := c.Cluster(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot get cluster")
	}

	if vmidFree, err := cluster.CheckID(ctx, int(vmID)); vmidFree {
		return nil, ErrVMIDFree
	} else if err != nil {
		return nil, err
	}

	vm, err := node.VirtualMachine(ctx, int(vmID))
	if err != nil {
		// The VMID is in use: a VM that just migrated off this node is not
		// deleted.
		return nil, fmt.Errorf("vm with id %d: %w %s: %w", vmID, ErrVMNotOnNode, nodeName, err)
	}

	// Proxmox refuses to destroy a VM whose process runs, paused or not.
	if vm.Status == proxmox.StatusVirtualMachineRunning {
		// A locked VM's stop task fails later, out of sight.
		if vm.Lock != "" {
			return nil, fmt.Errorf("cannot stop vm id %d: vm is locked (%s)", vmID, vm.Lock)
		}
		task, err := vm.Stop(ctx)
		if err != nil {
			return nil, fmt.Errorf("cannot stop vm id %d: %w", vmID, err)
		}
		return task, ErrVMStopping
	}

	// The destroy leaves a disk image behind when its storage's lock times
	// out, so the images go first: see freeVMImages.
	goFirst, err := c.imagesGoBeforeDestroy(ctx, vm)
	if err != nil {
		return nil, err
	}
	if goFirst {
		if err := c.freeVMImages(ctx, vm); err != nil {
			if errors.Is(err, ErrVMImagesRemain) {
				return nil, err
			}
			// Without the storage content API, such as without
			// Datastore.Allocate, the destroy removes them, as before.
			c.logger.Info("leaving the removal of the vm's disk images to its destroy", "vmID", vmID, "reason", err.Error())
		}
	}

	task, err := vm.Delete(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("cannot delete vm with id %d: %w", vmID, err)
	}

	return task, nil
}

// imagesGoBeforeDestroy reports whether DeleteVM removes the stopped VM's
// disk images before it destroys the VM. The images stay for the destroy, as
// before, wherever PVE might still use them or refuses the destroy: a
// template, whose images may back linked clones; a protected or locked VM; an
// HA-managed or replicated one, which PVE destroys only with purge, which
// DeleteVM does not send. They stay for it too when PVE
// refuses to list the VM's tasks or the replication jobs.
//
// It returns ErrVMImagesRemain, and the VM is not destroyed yet, while a task
// of the VM runs, such as the stop DeleteVM sent, which can still run after
// the VM shows stopped, or a clone of it, which holds its config's lock
// without setting the lock property; and when either listing gets no answer
// (gotNoAnswer). A destroy then would leave an image behind on a lock
// timeout, as one that runs beside the VM's stop did.
func (c *APIClient) imagesGoBeforeDestroy(ctx context.Context, vm *proxmox.VirtualMachine) (bool, error) {
	config := vm.VirtualMachineConfig
	if config == nil || bool(config.Template) || bool(config.Protection) || config.Lock != "" || vm.HA.Managed != 0 {
		return false, nil
	}

	leaveToDestroy := func(err error) (bool, error) {
		if gotNoAnswer(err) {
			return false, fmt.Errorf("%w: %w", ErrVMImagesRemain, err)
		}
		c.logger.Info("leaving the removal of the vm's disk images to its destroy", "vmID", vm.VMID, "reason", err.Error())
		return false, nil
	}

	busy, err := c.vmTaskRunning(ctx, vm)
	if err != nil {
		return leaveToDestroy(err)
	}
	if busy {
		return false, fmt.Errorf("%w: a task of vm %d is running", ErrVMImagesRemain, vm.VMID)
	}

	var jobs []*proxmox.ReplicationJob
	if err := c.Get(ctx, "/cluster/replication", &jobs); err != nil {
		return leaveToDestroy(err)
	}
	return !slices.ContainsFunc(jobs, func(job *proxmox.ReplicationJob) bool {
		return job != nil && uint64(job.Guest) == uint64(vm.VMID)
	}), nil
}

// CheckID checks if the vmid is available on the cluster.
// Returns true if the vmid is available, false if it is taken.
func (c *APIClient) CheckID(ctx context.Context, vmid int64) (bool, error) {
	cluster, err := c.Cluster(ctx)
	if err != nil {
		return false, fmt.Errorf("cannot get cluster")
	}
	return cluster.CheckID(ctx, int(vmid))
}

// GetTask returns a task associated with upID.
func (c *APIClient) GetTask(ctx context.Context, upID string) (*proxmox.Task, error) {
	task := proxmox.NewTask(proxmox.UPID(upID), c.Client)

	err := task.Ping(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot get task with UPID %s: %w", upID, err)
	}

	return task, nil
}

// vmTaskRunning reports whether a task of the VM still runs. The node's list
// of active tasks keeps a task whose worker ended without recording it, as
// when the pvedaemon process that forked it retires, until another task
// starts on the node; each listed task's own status, which PVE reads from its
// process, decides.
func (c *APIClient) vmTaskRunning(ctx context.Context, vm *proxmox.VirtualMachine) (bool, error) {
	node := (&proxmox.Node{}).New(c.Client, vm.Node)

	tasks, err := node.Tasks(ctx, &proxmox.NodeTasksOptions{Source: "active", VMID: int(vm.VMID)})
	if err != nil {
		return false, fmt.Errorf("cannot list active tasks for vm %d: %w", vm.VMID, err)
	}
	for _, listed := range tasks {
		if listed == nil {
			continue
		}
		task, err := c.GetTask(ctx, string(listed.UPID))
		if err != nil {
			return false, err
		}
		if !task.IsCompleted {
			return true, nil
		}
	}
	return false, nil
}

// HasActiveTask checks whether any task is still running for the VM.
func (c *APIClient) HasActiveTask(ctx context.Context, vm *proxmox.VirtualMachine) (bool, error) {
	node := (&proxmox.Node{}).New(c.Client, vm.Node)

	tasks, err := node.Tasks(ctx, &proxmox.NodeTasksOptions{Source: "active", VMID: int(vm.VMID)})
	if err != nil {
		return false, fmt.Errorf("cannot list active tasks for vm %d: %w", vm.VMID, err)
	}

	return len(tasks) > 0, nil
}

// GetReservableMemoryBytes returns the memory that can be reserved by a new VM, in bytes.
func (c *APIClient) GetReservableMemoryBytes(ctx context.Context, nodeName string, nodeMemoryAdjustment int64) (uint64, error) {
	node := (&proxmox.Node{}).New(c.Client, nodeName)

	if err := node.Status(ctx); err != nil {
		return 0, fmt.Errorf("cannot find node with name %s: %w", nodeName, err)
	}

	reservableMemory := uint64(float64(node.Memory.Total) / 100 * float64(nodeMemoryAdjustment))

	if nodeMemoryAdjustment == 0 {
		return node.Memory.Total, nil
	}

	vms, err := node.VirtualMachines(ctx)
	if err != nil {
		return 0, fmt.Errorf("cannot list vms for node %s: %w", nodeName, err)
	}

	for _, vm := range vms {
		// Ignore VM Templates, as they can't be started.
		if vm.Template {
			continue
		}
		if reservableMemory < vm.MaxMem {
			reservableMemory = 0
		} else {
			reservableMemory -= vm.MaxMem
		}
	}

	containers, err := node.Containers(ctx)
	if err != nil {
		return 0, fmt.Errorf("cannot list containers for node %s: %w", nodeName, err)
	}

	for _, ct := range containers {
		if reservableMemory < ct.MaxMem {
			reservableMemory = 0
		} else {
			reservableMemory -= ct.MaxMem
		}
	}

	return reservableMemory, nil
}

// ResizeDisk resizes a VM disk to the specified size.
func (c *APIClient) ResizeDisk(ctx context.Context, vm *proxmox.VirtualMachine, disk, size string) (*proxmox.Task, error) {
	return vm.ResizeDisk(ctx, disk, size)
}

// ResumeVM resumes the VM.
func (c *APIClient) ResumeVM(ctx context.Context, vm *proxmox.VirtualMachine) (*proxmox.Task, error) {
	return vm.Resume(ctx)
}

// StartVM starts the VM.
func (c *APIClient) StartVM(ctx context.Context, vm *proxmox.VirtualMachine) (*proxmox.Task, error) {
	return vm.Start(ctx)
}

// TagVM tags the VM.
func (c *APIClient) TagVM(ctx context.Context, vm *proxmox.VirtualMachine, tag string) (*proxmox.Task, error) {
	return vm.AddTag(ctx, tag)
}

// UnmountCloudInitISO unmounts the cloud-init iso from VM.
func (c *APIClient) UnmountCloudInitISO(ctx context.Context, vm *proxmox.VirtualMachine, device string) error {
	err := vm.UnmountCloudInitISO(ctx, device)
	if err != nil {
		return fmt.Errorf("unable to unmount cloud-init iso: %w", err)
	}

	if vm.HasTag(proxmox.MakeTag(proxmox.TagCloudInit)) {
		_, err = vm.RemoveTag(ctx, proxmox.MakeTag(proxmox.TagCloudInit))
	}
	return err
}

// CloudInitStatus returns the cloud-init status of the VM.
func (c *APIClient) CloudInitStatus(ctx context.Context, vm *proxmox.VirtualMachine) (running bool, err error) {
	if err := c.QemuAgentStatus(ctx, vm); err != nil {
		return false, errors.Wrap(err, "error waiting for agent")
	}

	pid, err := vm.AgentExec(ctx, []string{"cloud-init", "status"}, "")
	if err != nil {
		return false, errors.Wrap(err, "unable to get cloud-init status")
	}

	status, err := vm.WaitForAgentExecExit(ctx, pid, 2)
	if err != nil {
		return false, errors.Wrap(err, "unable to wait for agent exec")
	}

	if status.Exited == 1 && status.ExitCode == 0 && strings.Contains(status.OutData, "running") {
		return true, nil
	}
	if status.Exited == 1 && status.ExitCode != 0 {
		return false, ErrCloudInitFailed
	}

	return false, nil
}

// QemuAgentStatus returns the qemu-agent status of the VM.
func (c *APIClient) QemuAgentStatus(ctx context.Context, vm *proxmox.VirtualMachine) error {
	if err := vm.WaitForAgent(ctx, 5); err != nil {
		return errors.Wrap(err, "error waiting for agent")
	}

	return nil
}
