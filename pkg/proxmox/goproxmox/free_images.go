/*
Copyright 2026 IONOS Cloud.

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

package goproxmox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/luthermonson/go-proxmox"
)

// ErrVMImagesRemain is returned by DeleteVM when a disk image of the VM may
// remain after its pass of removals (see freeVMImages), or when the pass
// cannot start yet (see imagesGoBeforeDestroy). A later call tries again.
var ErrVMImagesRemain = errors.New("disk images of the VM remain before its deletion")

var (
	// imageRemovalTimeout bounds the wait for a pass's removal tasks, which
	// run side by side. PVE gives up on a storage lock after 10 seconds.
	imageRemovalTimeout = 30 * time.Second
	// taskPollInterval is how often a running task's status is read.
	taskPollInterval = time.Second

	// errNoTask: the answer to a removal named no task.
	errNoTask = errors.New("the removal answered no task")
	// errTaskRunning: the removal task was still running when its wait ended.
	errTaskRunning = errors.New("the removal task is still running")
)

// vmImage is a disk image of a VM on a storage.
type vmImage struct {
	storage string
	volid   string
}

// freeVMImages removes the disk images of the stopped VM that its config
// references, through the storage content API, and returns nil once a listing
// shows none of them left.
//
// PVE removes a disk image under its storage's lock. When the lock times out
// while PVE destroys a VM, it only warns ("Could not remove disk ..., check
// manually"): the task ends OK and the image stays on the storage, where it
// fails a later VM given the VMID. A removal through the storage content API
// fails instead, so it can be tried again. The VM's config holds the VMID
// meanwhile, so no other VM can be given it.
//
// It returns ErrVMImagesRemain when the listing after the removals still
// shows an image, or fails after a removal that can be tried again
// (removalCanBeRetried). It returns any other failure, unless a removal that
// can be tried again failed beside it; the caller then leaves the images to
// the destroy.
func (c *APIClient) freeVMImages(ctx context.Context, vm *proxmox.VirtualMachine) error {
	referenced := vmImageVolumes(vm.VirtualMachineConfig, uint64(vm.VMID))
	if len(referenced) == 0 {
		return nil
	}

	left, err := c.listVMImages(ctx, vm, referenced)
	if err != nil || len(left) == 0 {
		return err
	}

	// A final failure does not end the wait for an image whose removal can
	// be retried: that image is the one the destroy would leave behind.
	var retryErr, finalErr error
	for i, err := range c.removeImages(ctx, vm.Node, left) {
		switch {
		case err == nil:
		case removalCanBeRetried(err):
			retryErr = err
		case finalErr == nil:
			finalErr = fmt.Errorf("cannot remove disk image %s of vm %d: %w", left[i].volid, vm.VMID, err)
		}
	}
	if retryErr == nil && finalErr != nil {
		return finalErr
	}

	// Whether they went, the listing says.
	left, err = c.listVMImages(ctx, vm, referenced)
	if err != nil && retryErr != nil {
		return fmt.Errorf("%w: last removal error: %w; %w", ErrVMImagesRemain, retryErr, err)
	}
	if err != nil || len(left) == 0 {
		return err
	}
	if retryErr == nil {
		return fmt.Errorf("%w: %d of vm %d still listed", ErrVMImagesRemain, len(left), vm.VMID)
	}
	return fmt.Errorf("%w: %d of vm %d still listed, last removal error: %w", ErrVMImagesRemain, len(left), vm.VMID, retryErr)
}

// vmImageVolumes returns, by storage, the volumes that the VM's disks,
// cloud-init drive, EFI disk, TPM state and unused disks reference. A drive on
// no storage ("none", a host device's absolute path) and a CD-ROM other than
// the cloud-init drive are skipped.
func vmImageVolumes(config *proxmox.VirtualMachineConfig, vmID uint64) map[string]map[string]bool {
	volumes := map[string]map[string]bool{}
	if config == nil {
		return volumes
	}
	cloudInit := fmt.Sprintf("vm-%d-cloudinit", vmID)

	add := func(drive string) {
		volid, options, _ := strings.Cut(drive, ",")
		storage, _, found := strings.Cut(volid, ":")
		if !found || storage == "" || strings.HasPrefix(volid, "/") {
			return
		}
		if slices.Contains(strings.Split(options, ","), "media=cdrom") && !strings.Contains(volid, cloudInit) {
			return
		}
		if volumes[storage] == nil {
			volumes[storage] = map[string]bool{}
		}
		volumes[storage][volid] = true
	}

	for _, drive := range config.MergeDisks() {
		add(drive)
	}
	for _, drive := range config.Unuseds {
		add(drive)
	}
	add(config.EFIDisk0)
	add(config.TPMState0)

	return volumes
}

// listVMImages returns the referenced images that the VM's node lists on
// their storages as owned by the VM's VMID.
func (c *APIClient) listVMImages(ctx context.Context, vm *proxmox.VirtualMachine, referenced map[string]map[string]bool) ([]vmImage, error) {
	var images []vmImage
	for _, storage := range slices.Sorted(maps.Keys(referenced)) {
		var content []*proxmox.StorageContent
		path := fmt.Sprintf("/nodes/%s/storage/%s/content?content=images&vmid=%d", vm.Node, url.PathEscape(storage), vm.VMID)
		if err := c.Get(ctx, path, &content); err != nil {
			return nil, fmt.Errorf("cannot list the disk images of vm %d on storage %s: %w", vm.VMID, storage, err)
		}
		for _, item := range content {
			if item != nil && item.VMID == uint64(vm.VMID) && referenced[storage][item.Volid] {
				images = append(images, vmImage{storage: storage, volid: item.Volid})
			}
		}
	}
	return images, nil
}

// removeImages removes the images through the storage content API, all at
// once, and waits for their tasks, at most imageRemovalTimeout in all. It
// returns each removal's error, in the images' order.
func (c *APIClient) removeImages(ctx context.Context, node string, images []vmImage) []error {
	errs := make([]error, len(images))
	tasks := make([]*proxmox.Task, len(images))
	for i, image := range images {
		var upid proxmox.UPID
		path := fmt.Sprintf("/nodes/%s/storage/%s/content/%s", node, url.PathEscape(image.storage), url.PathEscape(image.volid))
		if err := c.Delete(ctx, path, &upid); err != nil {
			errs[i] = err
			continue
		}
		if upid == "" {
			errs[i] = errNoTask
			continue
		}
		tasks[i] = proxmox.NewTask(upid, c.Client)
	}

	ctx, cancel := context.WithTimeout(ctx, imageRemovalTimeout)
	defer cancel()

	for {
		running := 0
		for i, task := range tasks {
			if task == nil {
				continue
			}
			if done, err := pollRemoval(ctx, task); done {
				errs[i], tasks[i] = err, nil
				continue
			}
			running++
		}
		if running == 0 {
			return errs
		}
		select {
		case <-ctx.Done():
			for i, task := range tasks {
				if task != nil {
					errs[i] = fmt.Errorf("task %s: %w", task.UPID, errTaskRunning)
				}
			}
			return errs
		case <-time.After(taskPollInterval):
		}
	}
}

// pollRemoval reads a removal task's status once, and reports whether the
// task is done and how it ended. A poll no node answered says nothing about
// the task.
func pollRemoval(ctx context.Context, task *proxmox.Task) (bool, error) {
	if err := task.Ping(ctx); err != nil {
		if gotNoAnswer(err) {
			return false, nil
		}
		return true, fmt.Errorf("cannot read task %s: %w", task.UPID, err)
	}
	if task.Status != "stopped" {
		return false, nil
	}
	// PVE ends a task that warned with "WARNINGS: <n>": the image is gone or
	// the next listing shows it.
	if task.ExitStatus == "OK" || strings.HasPrefix(task.ExitStatus, "WARNINGS") {
		return true, nil
	}
	return true, fmt.Errorf("task %s failed: %s", task.UPID, task.ExitStatus)
}

// removalCanBeRetried reports whether a failed removal can go another time,
// the next listing saying what is left: PVE timed out on the storage's lock,
// no node answered, the answer named no task, the task outlived its wait, or
// the image is already gone.
func removalCanBeRetried(err error) bool {
	return isLockTimeout(err) || gotNoAnswer(err) || isGone(err) ||
		errors.Is(err, errNoTask) || errors.Is(err, errTaskRunning)
}

// isLockTimeout reports whether PVE timed out waiting for a lock: cfs_lock
// for a shared storage, lock_file for a local one. PVE gives up before it
// runs the locked code.
func isLockTimeout(err error) bool {
	msg := err.Error()
	return (strings.Contains(msg, "cfs-lock") && strings.Contains(msg, "got lock request timeout")) ||
		(strings.Contains(msg, "can't lock file") && strings.Contains(msg, "got timeout"))
}

// isGone reports whether PVE answered that something the removal needs does
// not exist, such as the image or its storage: the next listing says which.
func isGone(err error) bool {
	return strings.Contains(err.Error(), "does not exist")
}

// gotNoAnswer reports whether a request got no answer from a PVE node: no
// HTTP response at all, one cut off by its time limit, or a response that is
// not PVE's. go-proxmox returns PVE's own errors (400, 401, 403, 500, 501) as
// errors; any other status reaches its JSON decoding. pveproxy answers 595,
// 596 or 597 with an empty body when it cannot reach a node, and a proxy in
// front of PVE 502, 503 or 504 with an HTML one, neither of which decodes. A
// body the time limit cuts off is no *url.Error but is DeadlineExceeded.
func gotNoAnswer(err error) bool {
	var urlErr *url.Error
	var syntaxErr *json.SyntaxError
	return errors.As(err, &urlErr) || errors.As(err, &syntaxErr) || errors.Is(err, context.DeadlineExceeded)
}
