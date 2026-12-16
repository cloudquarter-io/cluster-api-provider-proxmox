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
	"errors"
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	"github.com/luthermonson/go-proxmox"
	"github.com/stretchr/testify/require"
)

const (
	freeDisk         = "nfs:105/vm-105-disk-0.qcow2"
	freeCloudInit    = "nfs:105/vm-105-cloudinit.qcow2"
	freeOtherDisk    = "nfs:999/vm-999-disk-0.qcow2"
	freeUnreferenced = "nfs:105/vm-105-disk-9.qcow2"
	// A UPID is "UPID:$node:$pid:$pstart:$startime:$dtype:$id:$user:".
	freeImgdelUPID  = "UPID:test:000D6BDA:041E0A54:654A5A1D:imgdel:105@nfs:root@pam:"
	freeDestroyUPID = "UPID:test:000D6BDA:041E0A55:654A5A1E:qmdestroy:105:root@pam:"
	freeStopUPID    = "UPID:test:002E25C8:028BDF53:6B219167:qmstop:105:root@pam:"

	freeListing   = "GET =~/nodes/test/storage/nfs/content"
	freeRemove    = "DELETE =~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2"
	freeRemoveCI  = "DELETE =~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-cloudinit.qcow2"
	freeTaskPoll  = "GET =~/nodes/test/tasks/.+imgdel.+/status"
	freeDestroy   = "DELETE =~/nodes/test/qemu/105"
	freeNotOurs   = "DELETE =~/nodes/test/storage/nfs/content/nfs:999"
	freeNotListed = "DELETE =~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-9.qcow2"
	freeReplJobs  = "GET =~/cluster/replication"
	freeActive    = "GET =~/nodes/test/tasks\\?"
)

// freeTestVM registers a stopped VM 105 on node test, with the config and
// the status fields given over the defaults, no replication job, no task
// running, and its destroy. It checks at the end that neither VM 999's disk nor VM 105's
// unreferenced image was removed.
func freeTestVM(t *testing.T, config map[string]any, status map[string]any) *APIClient {
	t.Helper()
	client := newTestClient(t)

	prevPoll, prevTimeout := taskPollInterval, imageRemovalTimeout
	taskPollInterval, imageRemovalTimeout = time.Millisecond, 5*time.Second
	t.Cleanup(func() { taskPollInterval, imageRemovalTimeout = prevPoll, prevTimeout })

	vmStatus := map[string]any{"vmid": 105, "status": proxmox.StatusVirtualMachineStopped}
	maps.Copy(vmStatus, status)

	httpmock.RegisterResponder(http.MethodGet, `=~/cluster/nextid`,
		httpmock.NewJsonResponderOrPanic(400, map[string]any{"data": "VM 105 already exists"}))
	httpmock.RegisterResponder(http.MethodGet, `=~/cluster/status`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": proxmox.NodeStatuses{{Name: "test"}}}))
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/status`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": proxmox.Node{Name: "test"}}))
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/qemu/105/status/current`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": vmStatus}))
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/qemu/105/config`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": config}))
	httpmock.RegisterResponder(http.MethodGet, `=~/cluster/replication`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": []any{}}))
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks\?`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": []any{}}))
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/qemu/105`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": freeDestroyUPID}))
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:999`, removalTask())
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-9.qcow2`, removalTask())
	t.Cleanup(func() {
		require.Zero(t, calls()[freeNotOurs], "another VM's disk was removed")
		require.Zero(t, calls()[freeNotListed], "an image the config does not reference was removed")
	})

	return client
}

// freeTestConfig is VM 105's config as PVE answers it: a disk and a
// cloud-init drive on storage nfs, an ISO, and a disk of VM 999.
func freeTestConfig() map[string]any {
	return map[string]any{
		"scsi0":   freeDisk + ",size=20G",
		"ide0":    "local:iso/user-data-105.iso,media=cdrom",
		"ide2":    freeCloudInit + ",media=cdrom",
		"virtio1": freeOtherDisk + ",size=1G",
	}
}

// listed answers a listing of storage nfs with the images of VM 105 given,
// VM 105's unreferenced image and VM 999's disk.
func listed(volids ...string) httpmock.Responder {
	content := make([]*proxmox.StorageContent, 0, 2+len(volids))
	content = append(content,
		&proxmox.StorageContent{Volid: freeOtherDisk, VMID: 999},
		&proxmox.StorageContent{Volid: freeUnreferenced, VMID: 105})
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

func noAnswer() httpmock.Responder {
	return httpmock.NewStringResponder(596, "").Once()
}

// refused is PVE's answer to a request the token may not make.
func refused() httpmock.Responder {
	return httpmock.NewJsonResponderOrPanic(http.StatusForbidden, map[string]any{"data": nil}).Once()
}

func calls() map[string]int {
	return httpmock.GetCallCountInfo()
}

func TestDeleteVM_RetriesARemovalThatTimedOutOnTheStoragesLock(t *testing.T) {
	tests := map[string]string{
		"shared storage": "cfs-lock 'storage-nfs' error: got lock request timeout",
		"local storage":  "can't lock file '/var/lock/pve-manager/pve-storage-nfs' - got timeout",
	}
	for name, lockTimeout := range tests {
		t.Run(name, func(t *testing.T) {
			client := freeTestVM(t, freeTestConfig(), nil)

			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`,
				listed(freeDisk, freeCloudInit).
					Then(listed(freeDisk)).
					Then(listed(freeDisk)).
					Then(listed()))
			httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`,
				removalTask().Then(removalTask()))
			httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-cloudinit.qcow2`,
				removalTask())
			// Polled in the images' order: disk, cloud-init drive, then disk again.
			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`,
				taskRunning().
					Then(taskStopped("OK")).
					Then(taskStopped(lockTimeout)).
					Then(taskStopped("WARNINGS: 1")))

			_, err := client.DeleteVM(context.Background(), "test", 105)
			require.ErrorIs(t, err, ErrVMImagesRemain)
			require.ErrorContains(t, err, lockTimeout)
			require.Zero(t, calls()[freeDestroy], "the VM is destroyed while an image remains")

			task, err := client.DeleteVM(context.Background(), "test", 105)
			require.NoError(t, err)
			require.Equal(t, "qmdestroy", task.Type)
			require.Equal(t, 1, calls()[freeDestroy])
			require.Equal(t, 2, calls()[freeRemove])
			require.Equal(t, 1, calls()[freeRemoveCI])
			require.Equal(t, 4, calls()[freeListing])
		})
	}
}

func TestDeleteVM_RetriesARemovalNoNodeAnswered(t *testing.T) {
	tests := []struct {
		name   string
		answer httpmock.Responder
	}{
		{name: "pveproxy cannot reach the node (596)", answer: noAnswer()},
		{name: "a proxy in front of PVE (502)", answer: httpmock.NewStringResponder(http.StatusBadGateway, "<html>Bad Gateway</html>").Once()},
		{name: "an answer that names no task", answer: httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": nil}).Once()},
		{name: "no HTTP answer", answer: httpmock.NewErrorResponder(errors.New("connection reset by peer")).Once()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := freeTestVM(t, freeTestConfig(), nil)

			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`,
				listed(freeDisk).Then(listed(freeDisk)).Then(listed(freeDisk)).Then(listed()))
			httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`,
				test.answer.Then(removalTask()))
			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`,
				noAnswer().Then(taskStopped("OK")))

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

func TestDeleteVM_DestroysOnceAnImageIsAlreadyGone(t *testing.T) {
	client := freeTestVM(t, freeTestConfig(), nil)

	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`,
		listed(freeDisk).Then(listed()))
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`,
		removalTask())
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`,
		taskStopped("zfs error: cannot open 'rpool/data/vm-105-disk-0': dataset does not exist"))

	task, err := client.DeleteVM(context.Background(), "test", 105)
	require.NoError(t, err)
	require.Equal(t, "qmdestroy", task.Type)
	require.Equal(t, 1, calls()[freeRemove])
	require.Equal(t, 2, calls()[freeListing])
}

func TestDeleteVM_WaitsWhileAnImageIsStillListed(t *testing.T) {
	tests := []struct {
		name     string
		relisted httpmock.Responder
		task     string
	}{
		{name: "after its removal ended OK", relisted: listed(freeDisk), task: "OK"},
		{name: "when the listing after a removal that timed out gets no answer", relisted: noAnswer(),
			task: "cfs-lock 'storage-nfs' error: got lock request timeout"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := freeTestVM(t, freeTestConfig(), nil)

			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`,
				listed(freeDisk).Then(test.relisted))
			httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`,
				removalTask())
			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`,
				taskStopped(test.task))

			_, err := client.DeleteVM(context.Background(), "test", 105)
			require.ErrorIs(t, err, ErrVMImagesRemain)
			require.NotContains(t, err.Error(), "%!")
			require.Zero(t, calls()[freeDestroy])
		})
	}
}

func TestDeleteVM_LeavesTheImagesToTheDestroyOnAFinalError(t *testing.T) {
	tests := []struct {
		name     string
		listing  httpmock.Responder
		removal  httpmock.Responder
		task     httpmock.Responder
		listings int
	}{
		{
			name:     "the first listing gets no answer",
			listing:  noAnswer(),
			listings: 1,
		},
		{
			name:     "the token lacks Datastore.Allocate",
			listing:  listed(freeDisk),
			removal:  httpmock.NewJsonResponderOrPanic(http.StatusForbidden, map[string]any{"data": nil}).Once(),
			listings: 1,
		},
		{
			name:     "the removal task fails otherwise",
			listing:  listed(freeDisk),
			removal:  removalTask(),
			task:     taskStopped("qemu-img: Could not open '/mnt/pve/nfs/images/105/vm-105-disk-0.qcow2': Permission denied"),
			listings: 1,
		},
		{
			name:     "the removal task's status cannot be read",
			listing:  listed(freeDisk),
			removal:  removalTask(),
			task:     httpmock.NewStringResponder(http.StatusInternalServerError, "").Once(),
			listings: 1,
		},
		{
			name:     "the listing after the removals gets no answer",
			listing:  listed(freeDisk).Then(noAnswer()),
			removal:  removalTask(),
			task:     taskStopped("OK"),
			listings: 2,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := freeTestVM(t, freeTestConfig(), nil)

			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`, test.listing)
			if test.removal != nil {
				httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`, test.removal)
			}
			if test.task != nil {
				httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`, test.task)
			}

			task, err := client.DeleteVM(context.Background(), "test", 105)
			require.NoError(t, err)
			require.Equal(t, "qmdestroy", task.Type)
			require.Equal(t, test.listings, calls()[freeListing])
		})
	}
}

func TestDeleteVM_WaitsForARemovalTaskAtMostItsTimeout(t *testing.T) {
	client := freeTestVM(t, freeTestConfig(), nil)
	imageRemovalTimeout = 20 * time.Millisecond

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

func TestDeleteVM_KeepsTheImagesForTheDestroyWherePVEMightRefuseIt(t *testing.T) {
	tests := []struct {
		name         string
		config       map[string]any
		status       map[string]any
		replications httpmock.Responder
		active       httpmock.Responder
	}{
		{name: "template", config: map[string]any{"template": 1}},
		{name: "protected", config: map[string]any{"protection": 1}},
		{name: "locked", config: map[string]any{"lock": "backup"}},
		{name: "HA-managed", status: map[string]any{"ha": map[string]any{"managed": 1}}},
		{name: "replicated", replications: httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": []any{
			map[string]any{"id": "105-0", "guest": 105, "target": "test2"},
		}})},
		{name: "replication jobs refused", replications: refused()},
		{name: "the VM's tasks refused", active: refused()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := freeTestConfig()
			maps.Copy(config, test.config)
			client := freeTestVM(t, config, test.status)
			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`, listed(freeDisk))
			if test.replications != nil {
				httpmock.RegisterResponder(http.MethodGet, `=~/cluster/replication`, test.replications)
			}
			if test.active != nil {
				httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks\?`, test.active)
			}

			_, err := client.DeleteVM(context.Background(), "test", 105)
			require.NoError(t, err)
			require.Zero(t, calls()[freeListing])
			require.Equal(t, 1, calls()[freeDestroy])
		})
	}
}

// activeStop lists the VM's stop among the node's active tasks.
func activeStop() httpmock.Responder {
	return httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": []any{
		map[string]any{"upid": freeStopUPID, "id": "105", "type": "qmstop"},
	}})
}

// stopStatus answers the status of the VM's stop.
func stopStatus(status string) httpmock.Responder {
	return httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": map[string]any{
		"upid": freeStopUPID, "node": "test", "status": status, "exitstatus": "OK",
	}})
}

func TestDeleteVM_WaitsWhileATaskOfTheVMRunsOrAListingGetsNoAnswer(t *testing.T) {
	tests := []struct {
		name         string
		replications httpmock.Responder
		active       httpmock.Responder
		status       httpmock.Responder
	}{
		{name: "its stop still running", active: activeStop(), status: stopStatus("running")},
		{name: "a clone of it running", active: httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": []any{
			map[string]any{"upid": "UPID:test:000D6BDB:041E0A56:654A5A1F:qmclone:105:root@pam:", "id": "105", "type": "qmclone"},
		}}), status: httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": map[string]any{
			"upid": "UPID:test:000D6BDB:041E0A56:654A5A1F:qmclone:105:root@pam:", "node": "test", "status": "running",
		}})},
		{name: "the VM's tasks not listed", active: noAnswer()},
		{name: "a listed task's status not read", active: activeStop(), status: noAnswer()},
		{name: "replication jobs not listed", replications: noAnswer()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := freeTestVM(t, freeTestConfig(), nil)
			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`, listed(freeDisk))
			if test.replications != nil {
				httpmock.RegisterResponder(http.MethodGet, `=~/cluster/replication`, test.replications)
			}
			if test.active != nil {
				httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks\?`, test.active)
			}
			if test.status != nil {
				httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/UPID.+/status`, test.status)
			}

			_, err := client.DeleteVM(context.Background(), "test", 105)
			require.ErrorIs(t, err, ErrVMImagesRemain)
			require.Zero(t, calls()[freeListing])
			require.Zero(t, calls()[freeDestroy], "the VM is destroyed while its images could not go first")
		})
	}
}

func TestDeleteVM_WaitsForARunningTaskListedAfterOneThatEnded(t *testing.T) {
	client := freeTestVM(t, freeTestConfig(), nil)
	cloneUPID := "UPID:test:000D6BDB:041E0A56:654A5A1F:qmclone:105:root@pam:"
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks\?`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": []any{
			map[string]any{"upid": freeStopUPID, "id": "105", "type": "qmstop"},
			map[string]any{"upid": cloneUPID, "id": "105", "type": "qmclone"},
		}}))
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/UPID.+qmstop.+/status`, stopStatus("stopped"))
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/UPID.+qmclone.+/status`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": map[string]any{
			"upid": cloneUPID, "node": "test", "status": "running",
		}}))

	_, err := client.DeleteVM(context.Background(), "test", 105)
	require.ErrorIs(t, err, ErrVMImagesRemain)
	require.Zero(t, calls()[freeDestroy])
}

func TestDeleteVM_LeavesTheImagesToTheDestroyWhenATaskStatusIsRefused(t *testing.T) {
	client := freeTestVM(t, freeTestConfig(), nil)
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks\?`, activeStop())
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/UPID.+qmstop.+/status`, refused())
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`, listed(freeDisk))

	_, err := client.DeleteVM(context.Background(), "test", 105)
	require.NoError(t, err)
	require.Zero(t, calls()[freeListing])
	require.Equal(t, 1, calls()[freeDestroy])
}

func TestDeleteVM_FreesTheImagesPastAListedTaskThatEnded(t *testing.T) {
	client := freeTestVM(t, freeTestConfig(), nil)
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks\?`, activeStop())
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/UPID.+qmstop.+/status`, stopStatus("stopped"))
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`, listed(freeDisk).Then(listed()))
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`, removalTask())
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`, taskStopped("OK"))

	_, err := client.DeleteVM(context.Background(), "test", 105)
	require.NoError(t, err)
	require.Equal(t, 1, calls()[freeRemove])
	require.Equal(t, 1, calls()[freeDestroy])
}

func TestDeleteVM_WaitsForARetryableRemovalBesideAFinalOne(t *testing.T) {
	tests := []struct {
		name    string
		removal httpmock.Responder
	}{
		{name: "a lock timeout", removal: removalTask()},
		{name: "an answer that names no task", removal: httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": nil}).Once()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := freeTestVM(t, freeTestConfig(), nil)

			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`,
				listed(freeDisk, freeCloudInit).Then(listed(freeDisk, freeCloudInit)))
			httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`,
				test.removal)
			httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-cloudinit.qcow2`,
				httpmock.NewJsonResponderOrPanic(http.StatusForbidden, map[string]any{"data": nil}).Once())
			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`,
				taskStopped("cfs-lock 'storage-nfs' error: got lock request timeout"))

			_, err := client.DeleteVM(context.Background(), "test", 105)
			require.ErrorIs(t, err, ErrVMImagesRemain)
			require.Zero(t, calls()[freeDestroy], "the VM is destroyed while an image whose removal can be retried remains")
		})
	}
}

func TestDeleteVM_FreesTheImagesOfAVMReplicatingNothing(t *testing.T) {
	client := freeTestVM(t, freeTestConfig(), nil)
	httpmock.RegisterResponder(http.MethodGet, `=~/cluster/replication`,
		httpmock.NewJsonResponderOrPanic(200, map[string]any{"data": []any{
			map[string]any{"id": "106-0", "guest": 106, "target": "test2"},
		}}))
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/storage/nfs/content`, listed(freeDisk).Then(listed()))
	httpmock.RegisterResponder(http.MethodDelete, `=~/nodes/test/storage/nfs/content/nfs:105%2Fvm-105-disk-0.qcow2`, removalTask())
	httpmock.RegisterResponder(http.MethodGet, `=~/nodes/test/tasks/.+imgdel.+/status`, taskStopped("OK"))

	_, err := client.DeleteVM(context.Background(), "test", 105)
	require.NoError(t, err)
	require.Equal(t, 1, calls()[freeReplJobs])
	require.Equal(t, 1, calls()[freeActive])
	require.Equal(t, 1, calls()[freeRemove])
	require.Equal(t, 1, calls()[freeDestroy])
}

func TestVMImageVolumes(t *testing.T) {
	config := proxmox.VirtualMachineConfig{
		SCSIs: map[string]string{"scsi0": freeDisk + ",size=20G"},
		IDEs: map[string]string{
			"ide0": "local:iso/user-data-105.iso,media=cdrom",
			"ide2": freeCloudInit + ",media=cdrom",
		},
		VirtIOs: map[string]string{"virtio1": freeOtherDisk + ",size=1G"},
		SATAs: map[string]string{
			"sata0": "/dev/disk/by-id/ata-disk",
			"sata1": "none,media=cdrom",
			"sata2": "/dev/disk/by-path/pci-0000:00:1f.2-ata-1",
		},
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
