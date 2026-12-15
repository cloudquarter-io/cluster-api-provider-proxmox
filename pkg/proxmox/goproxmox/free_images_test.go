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
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	"github.com/luthermonson/go-proxmox"
	"github.com/stretchr/testify/require"
)

const (
	freeDisk      = "nfs:105/vm-105-disk-0.qcow2"
	freeCloudInit = "nfs:vm-105-cloudinit"
	// A UPID is "UPID:$node:$pid:$pstart:$startime:$dtype:$id:$user:".
	freeImgdelUPID  = "UPID:test:000D6BDA:041E0A54:654A5A1D:imgdel:105@nfs:root@pam:"
	freeDestroyUPID = "UPID:test:000D6BDA:041E0A55:654A5A1E:qmdestroy:105:root@pam:"

	freeListing   = "GET =~/nodes/test/storage/nfs/content"
	freeRemove    = "DELETE =~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2"
	freeRemoveCI  = "DELETE =~/nodes/test/storage/nfs/content/nfs:vm-105-cloudinit"
	freeTaskPoll  = "GET =~/nodes/test/tasks/.+imgdel.+/status"
	freeDestroy   = "DELETE =~/nodes/test/qemu/105"
	freeOtherDisk = "nfs:999/vm-999-disk-0.qcow2"
)

// freeTestVM registers a stopped VM 105 on node test with a disk and a
// cloud-init drive on storage nfs, an ISO, a disk of VM 999, and its destroy.
func freeTestVM(t *testing.T, config map[string]any) *APIClient {
	t.Helper()
	client := newTestClient(t)

	prevPoll := taskPollInterval
	taskPollInterval = time.Millisecond
	t.Cleanup(func() { taskPollInterval = prevPoll })

	httpmock.RegisterResponder(http.MethodGet, `=~/cluster/nextid`,
		httpmock.NewJsonResponderOrPanic(400, map[string]any{"data": "VM 105 already exists"}))
	httpmock.RegisterResponder(http.MethodGet, `=~/cluster/status`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": proxmox.NodeStatuses{{Name: "test"}}}))
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/status`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": proxmox.Node{Name: "test"}}))
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/qemu/105/status/current`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": proxmox.VirtualMachine{Node: "test", VMID: 105, Status: proxmox.StatusVirtualMachineStopped}}))
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/qemu/105/config`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": config}))
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/qemu/105`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": freeDestroyUPID}))
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:999`, removalTask())
	t.Cleanup(func() {
		require.Zero(t, calls()["DELETE =~/nodes/test/storage/nfs/content/nfs:999"], "another VM's disk was removed")
	})

	return client
}

// freeTestConfig is VM 105's config as PVE answers it.
func freeTestConfig() map[string]any {
	return map[string]any{
		"scsi0":   freeDisk + ",size=20G",
		"ide0":    "local:iso/user-data-105.iso,media=cdrom",
		"ide2":    freeCloudInit + ",media=cdrom",
		"virtio1": freeOtherDisk + ",size=1G",
	}
}

// listed answers a listing of storage nfs with the images, and VM 999's disk.
func listed(volids ...string) httpmock.Responder {
	content := make([]*proxmox.StorageContent, 0, 1+len(volids))
	content = append(content, &proxmox.StorageContent{Volid: freeOtherDisk, VMID: 999})
	for _, volid := range volids {
		content = append(content, &proxmox.StorageContent{Volid: volid, VMID: 105})
	}
	return httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": content}).Once()
}

func removalTask() httpmock.Responder {
	return httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": freeImgdelUPID}).Once()
}

func taskStopped(exitStatus string) httpmock.Responder {
	return httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": map[string]any{
		"upid": freeImgdelUPID, "node": "test", "status": "stopped", "exitstatus": exitStatus,
	}}).Once()
}

func taskRunning() httpmock.Responder {
	return httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": map[string]any{
		"upid": freeImgdelUPID, "node": "test", "status": "running",
	}}).Once()
}

func calls() map[string]int {
	return httpmock.GetCallCountInfo()
}

func TestDeleteVM_RetriesARemovalThatTimedOutOnTheStoragesLock(t *testing.T) {
	client := freeTestVM(t, freeTestConfig())

	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`,
		listed(freeDisk, freeCloudInit).
			Then(listed(freeDisk)).
			Then(listed(freeDisk)).
			Then(listed()))
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`,
		removalTask().Then(removalTask()))
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:vm-105-cloudinit`,
		removalTask())
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`,
		taskRunning().
			Then(taskStopped("cfs-lock 'storage-nfs' error: got lock request timeout")).
			Then(taskStopped("OK")).
			Then(taskStopped("OK")))

	_, err := client.DeleteVM(context.Background(), "test", 105)
	require.ErrorIs(t, err, ErrVMImagesRemain)
	require.ErrorContains(t, err, "got lock request timeout")
	require.Zero(t, calls()[freeDestroy], "the VM is destroyed while an image remains")

	task, err := client.DeleteVM(context.Background(), "test", 105)
	require.NoError(t, err)
	require.Equal(t, "qmdestroy", task.Type)
	require.Equal(t, 1, calls()[freeDestroy])
	require.Equal(t, 2, calls()[freeRemove])
	require.Equal(t, 1, calls()[freeRemoveCI])
	require.Equal(t, 4, calls()[freeListing])
}

func TestDeleteVM_RetriesARemovalNoNodeAnswered(t *testing.T) {
	tests := []struct {
		name   string
		answer httpmock.Responder
	}{
		{name: "pveproxy cannot reach the node (596)", answer: httpmock.NewStringResponder(596, "").Once()},
		{name: "a proxy in front of PVE (502)", answer: httpmock.NewStringResponder(http.StatusBadGateway, "<html>Bad Gateway</html>").Once()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := freeTestVM(t, freeTestConfig())

			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`,
				listed(freeDisk).Then(listed(freeDisk)).Then(listed(freeDisk)).Then(listed()))
			httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`,
				test.answer.Then(removalTask()))
			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`,
				httpmock.NewStringResponder(596, "").Once().Then(taskStopped("OK")))

			_, err := client.DeleteVM(context.Background(), "test", 105)
			require.ErrorIs(t, err, ErrVMImagesRemain)
			require.Zero(t, calls()[freeDestroy], "the VM is destroyed while an image remains")

			task, err := client.DeleteVM(context.Background(), "test", 105)
			require.NoError(t, err)
			require.Equal(t, "qmdestroy", task.Type)
			require.Equal(t, 2, calls()[freeRemove])
			require.Equal(t, 2, calls()[freeTaskPoll], "a task poll no node answered ends the wait")
		})
	}
}

func TestDeleteVM_RetriesAListingNoNodeAnswered(t *testing.T) {
	client := freeTestVM(t, freeTestConfig())

	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`,
		httpmock.NewStringResponder(596, "").Once())

	_, err := client.DeleteVM(context.Background(), "test", 105)
	require.ErrorIs(t, err, ErrVMImagesRemain)
	require.Zero(t, calls()[freeDestroy])
}

func TestDeleteVM_DestroysOnceAnImageIsAlreadyGone(t *testing.T) {
	client := freeTestVM(t, freeTestConfig())

	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`,
		listed(freeDisk).Then(listed()))
	// go-proxmox returns PVE's 500 as its status line, which carries PVE's message.
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`,
		httpmock.Responder(func(*http.Request) (*http.Response, error) {
			res := httpmock.NewStringResponse(http.StatusInternalServerError, "")
			res.Status = "500 volume '" + freeDisk + "' does not exist"
			return res, nil
		}).Once())

	task, err := client.DeleteVM(context.Background(), "test", 105)
	require.NoError(t, err)
	require.Equal(t, "qmdestroy", task.Type)
	require.Equal(t, 1, calls()[freeRemove])
	require.Equal(t, 2, calls()[freeListing])
}

func TestDeleteVM_LeavesTheImagesToTheDestroyOnAFinalError(t *testing.T) {
	tests := []struct {
		name    string
		removal httpmock.Responder
		task    httpmock.Responder
	}{
		{
			name:    "the token lacks Datastore.Allocate",
			removal: httpmock.NewJsonResponderOrPanic(http.StatusForbidden, map[string]any{"data": nil}).Once(),
		},
		{
			name:    "the removal task fails otherwise",
			removal: removalTask(),
			task:    taskStopped("qemu-img: Could not open '/mnt/pve/nfs/images/105/vm-105-disk-0.qcow2': Permission denied"),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := freeTestVM(t, freeTestConfig())

			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`, listed(freeDisk))
			httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`, test.removal)
			if test.task != nil {
				httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`, test.task)
			}

			task, err := client.DeleteVM(context.Background(), "test", 105)
			require.NoError(t, err)
			require.Equal(t, "qmdestroy", task.Type)
			require.Equal(t, 1, calls()[freeRemove])
			require.Equal(t, 1, calls()[freeListing], "a final error ends the removal")
		})
	}
}

func TestDeleteVM_WaitsForARemovalTaskAtMostItsTimeout(t *testing.T) {
	client := freeTestVM(t, freeTestConfig())
	prev := imageTaskTimeout
	imageTaskTimeout = 20 * time.Millisecond
	t.Cleanup(func() { imageTaskTimeout = prev })

	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`, listed(freeDisk).Then(listed(freeDisk)))
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`, removalTask())
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": map[string]any{
			"upid": freeImgdelUPID, "node": "test", "status": "running",
		}}))

	_, err := client.DeleteVM(context.Background(), "test", 105)
	require.ErrorIs(t, err, ErrVMImagesRemain)
	require.ErrorIs(t, err, errTaskRunning)
	require.Zero(t, calls()[freeDestroy])
}

func TestDeleteVM_KeepsTheImagesOfAVMPVERefusesToDestroy(t *testing.T) {
	tests := map[string]map[string]any{
		"template":  {"template": 1},
		"protected": {"protection": 1},
		"locked":    {"lock": "backup"},
	}
	for name, set := range tests {
		t.Run(name, func(t *testing.T) {
			config := freeTestConfig()
			maps.Copy(config, set)
			client := freeTestVM(t, config)

			_, err := client.DeleteVM(context.Background(), "test", 105)
			require.NoError(t, err)
			require.Zero(t, calls()[freeListing])
			require.Equal(t, 1, calls()[freeDestroy])
		})
	}
}

func TestVMImageVolumes(t *testing.T) {
	config := proxmox.VirtualMachineConfig{
		SCSIs: map[string]string{"scsi0": freeDisk + ",size=20G"},
		IDEs: map[string]string{
			"ide0": "local:iso/user-data-105.iso,media=cdrom",
			"ide2": freeCloudInit + ",media=cdrom",
		},
		VirtIOs:   map[string]string{"virtio1": freeOtherDisk + ",size=1G"},
		SATAs:     map[string]string{"sata0": "/dev/disk/by-id/ata-disk", "sata1": "none,media=cdrom"},
		Unuseds:   map[string]string{"unused0": "local-lvm:vm-105-disk-3"},
		EFIDisk0:  "nfs:105/vm-105-disk-1.qcow2,efitype=4m",
		TPMState0: "nfs:105/vm-105-disk-2.raw,version=v2.0",
	}

	require.Equal(t, map[string]map[string]bool{
		"nfs": {
			freeDisk: true, freeCloudInit: true, freeOtherDisk: true,
			"nfs:105/vm-105-disk-1.qcow2": true, "nfs:105/vm-105-disk-2.raw": true,
		},
		"local-lvm": {"local-lvm:vm-105-disk-3": true},
	}, vmImageVolumes(&config, 105))
}
