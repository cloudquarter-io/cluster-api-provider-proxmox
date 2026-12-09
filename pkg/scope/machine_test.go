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

package scope

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/stretchr/testify/require"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	infrav1 "github.com/ionos-cloud/cluster-api-provider-proxmox/api/v1alpha2"
	"github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/kubernetes/ipam"
	capmox "github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/proxmox"
	"github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/proxmox/proxmoxtest"
)

func TestNewMachineScope_MissingParams(t *testing.T) {
	client := fake.NewClientBuilder().Build()

	tests := []struct {
		name   string
		params MachineScopeParams
	}{
		{"missing client", MachineScopeParams{Cluster: &clusterv1.Cluster{}, Machine: &clusterv1.Machine{}, InfraCluster: &ClusterScope{}, ProxmoxMachine: &infrav1.ProxmoxMachine{}, IPAMHelper: &ipam.Helper{}}},
		{"missing machine", MachineScopeParams{Client: client, Cluster: &clusterv1.Cluster{}, InfraCluster: &ClusterScope{}, ProxmoxMachine: &infrav1.ProxmoxMachine{}, IPAMHelper: &ipam.Helper{}}},
		{"missing cluster", MachineScopeParams{Client: client, Machine: &clusterv1.Machine{}, InfraCluster: &ClusterScope{}, ProxmoxMachine: &infrav1.ProxmoxMachine{}, IPAMHelper: &ipam.Helper{}}},
		{"missing proxmox machine", MachineScopeParams{Client: client, Cluster: &clusterv1.Cluster{}, Machine: &clusterv1.Machine{}, InfraCluster: &ClusterScope{}, IPAMHelper: &ipam.Helper{}}},
		{"missing proxmox cluster", MachineScopeParams{Client: client, Cluster: &clusterv1.Cluster{}, Machine: &clusterv1.Machine{}, ProxmoxMachine: &infrav1.ProxmoxMachine{}, IPAMHelper: &ipam.Helper{}}},
		{"missing ipam helper", MachineScopeParams{Client: client, Cluster: &clusterv1.Cluster{}, Machine: &clusterv1.Machine{}, InfraCluster: &ClusterScope{}, ProxmoxMachine: &infrav1.ProxmoxMachine{}}},
		{"missing scheme", MachineScopeParams{Client: client, Cluster: &clusterv1.Cluster{}, Machine: &clusterv1.Machine{}, InfraCluster: &ClusterScope{}, ProxmoxMachine: &infrav1.ProxmoxMachine{}, IPAMHelper: &ipam.Helper{}}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := NewMachineScope(test.params)
			require.Error(t, err)
		})
	}
}

func TestMachineScope_Role(t *testing.T) {
	m := clusterv1.Machine{}
	scope := MachineScope{
		Machine: &m,
	}

	require.Equal(t, scope.Role(), "node")

	m.SetLabels(map[string]string{clusterv1.MachineControlPlaneLabel: "kcp"})
	require.Equal(t, scope.Role(), "control-plane")
}

func TestMachineScope_GetProviderID(t *testing.T) {
	p := infrav1.ProxmoxMachine{
		Spec: infrav1.ProxmoxMachineSpec{},
	}
	scope := MachineScope{
		ProxmoxMachine: &p,
	}

	require.Empty(t, scope.GetProviderID())

	scope.SetProviderID("6b08012f-f589-4c3f-bffa-cf9fa8b29e02")
	require.Equal(t, scope.GetProviderID(), "proxmox://6b08012f-f589-4c3f-bffa-cf9fa8b29e02")
}

func TestMachineScope_GetVirtualMachineID(t *testing.T) {
	p := infrav1.ProxmoxMachine{
		Spec: infrav1.ProxmoxMachineSpec{},
	}
	scope := MachineScope{
		ProxmoxMachine: &p,
	}

	require.Equal(t, scope.GetVirtualMachineID(), int64(-1))

	scope.SetVirtualMachineID(100)
	require.Equal(t, scope.GetVirtualMachineID(), int64(100))
}

func TestMachineScope_VirtualMachineCloneStarted(t *testing.T) {
	tests := []struct {
		name    string
		vmID    *int64
		taskRef *string
		started bool
	}{
		{"nothing started", nil, nil, false},
		{"vm id set", new(int64(100)), nil, true},
		{"clone task set", nil, new("UPID:pve:00000001:00000001:00000001:qmclone:100:root@pam:"), true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stored := &infrav1.ProxmoxMachine{
				ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: metav1.NamespaceDefault},
				Spec:       infrav1.ProxmoxMachineSpec{VirtualMachineID: test.vmID},
				Status:     infrav1.ProxmoxMachineStatus{TaskRef: test.taskRef},
			}
			scope := newCloneStartedScope(t, stored)

			started, err := scope.VirtualMachineCloneStarted(context.Background())
			require.NoError(t, err)
			require.Equal(t, test.started, started)
		})
	}
}

func TestMachineScope_VirtualMachineCloneStarted_NotFound(t *testing.T) {
	scope := newCloneStartedScope(t)

	_, err := scope.VirtualMachineCloneStarted(context.Background())
	require.Error(t, err)
}

// newCloneStartedScope returns a scope whose ProxmoxMachine has nothing set, as a stale cache
// would return it, and whose client holds the stored objects.
func newCloneStartedScope(t *testing.T, stored ...client.Object) *MachineScope {
	scheme := runtime.NewScheme()
	require.NoError(t, infrav1.AddToScheme(scheme))
	kubeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(stored...).Build()

	scope, err := NewMachineScope(MachineScopeParams{
		Client:         kubeClient,
		Cluster:        &clusterv1.Cluster{},
		Machine:        &clusterv1.Machine{},
		InfraCluster:   &ClusterScope{ProxmoxCluster: &infrav1.ProxmoxCluster{}},
		ProxmoxMachine: &infrav1.ProxmoxMachine{ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: metav1.NamespaceDefault}},
		IPAMHelper:     &ipam.Helper{},
	})
	require.NoError(t, err)
	return scope
}

func TestMachineScope_SetReady(t *testing.T) {
	p := infrav1.ProxmoxMachine{
		Spec: infrav1.ProxmoxMachineSpec{},
	}
	scope := MachineScope{
		ProxmoxMachine: &p,
	}

	scope.SetReady()
	require.True(t, *scope.ProxmoxMachine.Status.Initialization.Provisioned)

	scope.SetNotReady()
	require.False(t, *scope.ProxmoxMachine.Status.Initialization.Provisioned)
}

func TestMachineScope_HasFailed(t *testing.T) {
	p := infrav1.ProxmoxMachine{
		Spec: infrav1.ProxmoxMachineSpec{},
	}
	scope := MachineScope{
		ProxmoxMachine: &p,
	}

	require.False(t, scope.HasFailed())
}

func TestMachineScope_SkipQemuCheckEnabled(t *testing.T) {
	p := infrav1.ProxmoxMachine{
		Spec: infrav1.ProxmoxMachineSpec{
			Checks: &infrav1.ProxmoxMachineChecks{
				SkipCloudInitStatus: new(true),
			},
		},
	}
	scope := MachineScope{
		ProxmoxMachine: &p,
	}

	require.True(t, scope.SkipCloudInitCheck())
}

func TestMachineScope_SkipQemuCheck(t *testing.T) {
	p := infrav1.ProxmoxMachine{
		Spec: infrav1.ProxmoxMachineSpec{},
	}
	scope := MachineScope{
		ProxmoxMachine: &p,
	}

	require.False(t, scope.SkipCloudInitCheck())
}

func TestMachineScope_SkipCloudInitCheckEnabled(t *testing.T) {
	p := infrav1.ProxmoxMachine{
		Spec: infrav1.ProxmoxMachineSpec{
			Checks: &infrav1.ProxmoxMachineChecks{
				SkipCloudInitStatus: new(true),
			},
		},
	}
	scope := MachineScope{
		ProxmoxMachine: &p,
	}

	require.True(t, scope.SkipCloudInitCheck())
}

func TestMachineScope_SkipCloudInit(t *testing.T) {
	p := infrav1.ProxmoxMachine{
		Spec: infrav1.ProxmoxMachineSpec{},
	}
	scope := MachineScope{
		ProxmoxMachine: &p,
	}

	require.False(t, scope.SkipQemuGuestCheck())
}

func TestMachineScope_DNSServers(t *testing.T) {
	clusterDNS := []string{"192.0.2.53"}
	cluster := &infrav1.ProxmoxCluster{
		Spec: infrav1.ProxmoxClusterSpec{
			DNSServers: clusterDNS,
			ZoneConfigs: []infrav1.ZoneConfigSpec{
				{Zone: new("zone-a"), DNSServers: []string{"10.0.1.2", "10.0.1.3"}},
				{Zone: new("zone-b")},
			},
		},
	}
	newScope := func(failureDomain string) *MachineScope {
		scope := &MachineScope{
			Machine:        &clusterv1.Machine{Spec: clusterv1.MachineSpec{FailureDomain: failureDomain}},
			InfraCluster:   &ClusterScope{ProxmoxCluster: cluster},
			ProxmoxMachine: &infrav1.ProxmoxMachine{},
		}
		require.NoError(t, scope.resolvePlacement())
		return scope
	}

	require.Equal(t, []string{"10.0.1.2", "10.0.1.3"}, newScope("zone-a").DNSServers(), "a zone's nameservers reach its machines")
	require.Equal(t, clusterDNS, newScope("zone-b").DNSServers(), "a zone without nameservers falls back to the cluster's")
	require.Equal(t, clusterDNS, newScope("").DNSServers(), "a machine in no zone reads the cluster's")
}

func TestMachineScope_ResolvePlacement(t *testing.T) {
	cluster := &infrav1.ProxmoxCluster{
		Spec: infrav1.ProxmoxClusterSpec{
			AllowedNodes: []string{"cluster-node1", "cluster-node2"},
			ZoneConfigs: []infrav1.ZoneConfigSpec{
				{
					Zone:  new("zone-a"),
					Nodes: []string{"pve1", "pve2"},
				},
				{
					Zone: new("zone-b"),
					// No explicit nodes.
				},
			},
		},
	}

	newScope := func(failureDomain string, proxmoxMachine *infrav1.ProxmoxMachine) *MachineScope {
		return &MachineScope{
			Machine: &clusterv1.Machine{
				Spec: clusterv1.MachineSpec{FailureDomain: failureDomain},
			},
			InfraCluster:   &ClusterScope{ProxmoxCluster: cluster},
			ProxmoxMachine: proxmoxMachine,
		}
	}

	t.Run("machine spec nodes take precedence over cluster spec", func(t *testing.T) {
		scope := newScope("", &infrav1.ProxmoxMachine{
			Spec: infrav1.ProxmoxMachineSpec{AllowedNodes: []string{"spec-node1"}},
		})
		require.NoError(t, scope.resolvePlacement())
		require.Equal(t, []string{"spec-node1"}, scope.AllowedNodes())
		require.Nil(t, scope.Zone())
	})

	t.Run("cluster spec fallback when machine spec is empty", func(t *testing.T) {
		scope := newScope("", &infrav1.ProxmoxMachine{})
		require.NoError(t, scope.resolvePlacement())
		require.Equal(t, []string{"cluster-node1", "cluster-node2"}, scope.AllowedNodes())
	})

	t.Run("network zone resolved without failure domain", func(t *testing.T) {
		scope := newScope("", &infrav1.ProxmoxMachine{
			Spec: infrav1.ProxmoxMachineSpec{
				Network: &infrav1.NetworkSpec{Zone: new("net-zone")},
			},
		})
		require.NoError(t, scope.resolvePlacement())
		require.Equal(t, "net-zone", *scope.Zone())
	})

	t.Run("failure domain nodes and zone win over specs", func(t *testing.T) {
		scope := newScope("zone-a", &infrav1.ProxmoxMachine{
			Spec: infrav1.ProxmoxMachineSpec{
				AllowedNodes: []string{"spec-node1"},
				Network:      &infrav1.NetworkSpec{Zone: new("net-zone")},
			},
		})
		require.NoError(t, scope.resolvePlacement())
		require.Equal(t, []string{"pve1", "pve2"}, scope.AllowedNodes())
		require.Equal(t, "zone-a", *scope.Zone())
	})

	t.Run("zone without nodes falls back to specs", func(t *testing.T) {
		scope := newScope("zone-b", &infrav1.ProxmoxMachine{
			Spec: infrav1.ProxmoxMachineSpec{AllowedNodes: []string{"spec-node1"}},
		})
		require.NoError(t, scope.resolvePlacement())
		require.Equal(t, []string{"spec-node1"}, scope.AllowedNodes())
		require.Equal(t, "zone-b", *scope.Zone())
	})

	t.Run("zone not found returns typed error, fallbacks stay usable", func(t *testing.T) {
		scope := newScope("zone-c", &infrav1.ProxmoxMachine{})
		err := scope.resolvePlacement()
		require.Error(t, err)
		require.ErrorAs(t, err, &FailureDomainNotFoundError{})
		require.Contains(t, err.Error(), "zone-c")
		// The scope must remain usable for paths that proceed anyway (deletion).
		require.Equal(t, []string{"cluster-node1", "cluster-node2"}, scope.AllowedNodes())
	})
}

func TestMachineScope_SkipQemuDisablesCloudInitCheck(t *testing.T) {
	p := infrav1.ProxmoxMachine{
		Spec: infrav1.ProxmoxMachineSpec{
			Checks: &infrav1.ProxmoxMachineChecks{
				SkipQemuGuestAgent: new(true),
			},
		},
	}
	scope := MachineScope{
		ProxmoxMachine: &p,
	}

	require.True(t, scope.SkipCloudInitCheck())
}

func TestMachineScope_GetBootstrapSecret(t *testing.T) {
	client := fake.NewClientBuilder().Build()
	p := infrav1.ProxmoxMachine{
		ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: "test"},
		Spec:       infrav1.ProxmoxMachineSpec{},
	}
	m := clusterv1.Machine{
		ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: "test"},
		Spec: clusterv1.MachineSpec{
			Bootstrap: clusterv1.Bootstrap{
				DataSecretName: new("bootstrap"),
			},
		},
		Status: clusterv1.MachineStatus{},
	}
	scope := MachineScope{
		ProxmoxMachine: &p,
		client:         client,
		Machine:        &m,
	}

	secret := corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "bootstrap",
			Namespace: "test",
		},
	}
	require.NoErrorf(t, client.Create(context.Background(), &secret), "")

	bootstrapSecret := corev1.Secret{}
	require.NoErrorf(t, scope.GetBootstrapSecret(context.Background(), &bootstrapSecret), "")
	require.Equal(t, secret.GetName(), bootstrapSecret.GetName())
}

func TestMachineScope_ZoneCloneInputs(t *testing.T) {
	cluster := &infrav1.ProxmoxCluster{
		Spec: infrav1.ProxmoxClusterSpec{
			ZoneConfigs: []infrav1.ZoneConfigSpec{
				{
					Zone:           new("zone-a"),
					Nodes:          []string{"pve-a1"},
					TemplateSource: &infrav1.TemplateSource{SourceNode: new("pve-a1"), TemplateID: new(int32(9000))},
					Storage:        new("ceph-a"),
					Pool:           new("capi-a"),
					NetworkDevices: []infrav1.ZoneNetworkDevice{
						{Name: "net0", Bridge: new("vmbr-a"), VLAN: new(int32(110))},
					},
				},
				{
					Zone: new("zone-b"),
					// Declares none of the clone inputs.
				},
			},
		},
	}
	machine := func() *infrav1.ProxmoxMachine {
		return &infrav1.ProxmoxMachine{
			Spec: infrav1.ProxmoxMachineSpec{
				VirtualMachineCloneSpec: infrav1.VirtualMachineCloneSpec{
					TemplateSource: infrav1.TemplateSource{SourceNode: new("pve1"), TemplateID: new(int32(123))},
					Storage:        new("local"),
					Pool:           new("capi"),
				},
				Network: &infrav1.NetworkSpec{
					NetworkDevices: []infrav1.NetworkDevice{
						{Name: "net0", Bridge: new("vmbr0"), Model: new("virtio"), MTU: new(int32(1500)), VLAN: new(int32(100)), Queues: new(int32(4))},
						{Name: "net1", Bridge: new("vmbr1")},
					},
				},
			},
		}
	}
	newScope := func(failureDomain string, proxmoxMachine *infrav1.ProxmoxMachine) *MachineScope {
		scope := &MachineScope{
			Machine:        &clusterv1.Machine{Spec: clusterv1.MachineSpec{FailureDomain: failureDomain}},
			InfraCluster:   &ClusterScope{ProxmoxCluster: cluster},
			ProxmoxMachine: proxmoxMachine,
		}
		require.NoError(t, scope.resolvePlacement())
		return scope
	}

	t.Run("no zone reads the machine's inputs", func(t *testing.T) {
		scope := newScope("", machine())
		require.Equal(t, int32(123), scope.TemplateID())
		require.Equal(t, "pve1", scope.SourceNode())
		require.Equal(t, "local", *scope.Storage())
		require.Equal(t, "capi", *scope.Pool())
		require.Equal(t, machine().Spec.Network.NetworkDevices, scope.NetworkDevices())
	})

	t.Run("a zone without inputs reads the machine's", func(t *testing.T) {
		scope := newScope("zone-b", machine())
		require.Equal(t, int32(123), scope.TemplateID())
		require.Equal(t, "local", *scope.Storage())
		require.Equal(t, "capi", *scope.Pool())
		require.Equal(t, machine().Spec.Network.NetworkDevices, scope.NetworkDevices())
	})

	t.Run("the zone's template, storage and pool replace the machine's", func(t *testing.T) {
		scope := newScope("zone-a", machine())
		require.Equal(t, int32(9000), scope.TemplateID())
		require.Equal(t, "pve-a1", scope.SourceNode())
		require.Nil(t, scope.TemplateSelectorTags())
		require.Equal(t, infrav1.TemplateMatchPolicyExact, scope.TemplateMatchPolicy())
		require.Equal(t, "ceph-a", *scope.Storage())
		require.Equal(t, "capi-a", *scope.Pool())
	})

	t.Run("neither the zone nor the machine names a pool", func(t *testing.T) {
		proxmoxMachine := machine()
		proxmoxMachine.Spec.Pool = nil
		require.Nil(t, newScope("zone-b", proxmoxMachine).Pool())
	})

	t.Run("a zone selector replaces a machine vmid", func(t *testing.T) {
		selectorCluster := cluster.DeepCopy()
		selectorCluster.Spec.ZoneConfigs[0].TemplateSource = &infrav1.TemplateSource{
			TemplateSelector: &infrav1.TemplateSelector{MatchTags: []string{"zone-a"}, MatchPolicy: infrav1.TemplateMatchPolicyBest},
		}
		scope := &MachineScope{
			Machine:        &clusterv1.Machine{Spec: clusterv1.MachineSpec{FailureDomain: "zone-a"}},
			InfraCluster:   &ClusterScope{ProxmoxCluster: selectorCluster},
			ProxmoxMachine: machine(),
		}
		require.NoError(t, scope.resolvePlacement())
		require.Equal(t, int32(-1), scope.TemplateID())
		require.Equal(t, "", scope.SourceNode())
		require.Equal(t, []string{"zone-a"}, scope.TemplateSelectorTags())
		require.Equal(t, infrav1.TemplateMatchPolicyBest, scope.TemplateMatchPolicy())
	})

	t.Run("the zone's devices override by name and keep the rest", func(t *testing.T) {
		scope := newScope("zone-a", machine())
		require.NoError(t, scope.validateZoneDevices())
		devices := scope.NetworkDevices()
		require.Len(t, devices, 2)
		// net0: bridge and vlan from the zone, model, mtu and queues kept.
		require.Equal(t, infrav1.NetName("net0"), devices[0].Name)
		require.Equal(t, "vmbr-a", *devices[0].Bridge)
		require.Equal(t, int32(110), *devices[0].VLAN)
		require.Equal(t, "virtio", *devices[0].Model)
		require.Equal(t, int32(1500), *devices[0].MTU)
		require.Equal(t, int32(4), *devices[0].Queues)
		// net1 untouched.
		require.Equal(t, "vmbr1", *devices[1].Bridge)
		require.Nil(t, devices[1].VLAN)
		// The machine's own spec is not rewritten.
		require.Equal(t, "vmbr0", *scope.ProxmoxMachine.Spec.Network.NetworkDevices[0].Bridge)
	})

	t.Run("a nameless zone device overrides net0", func(t *testing.T) {
		nameless := cluster.DeepCopy()
		nameless.Spec.ZoneConfigs[0].NetworkDevices = []infrav1.ZoneNetworkDevice{{VLAN: new(int32(120))}}
		scope := &MachineScope{
			Machine:        &clusterv1.Machine{Spec: clusterv1.MachineSpec{FailureDomain: "zone-a"}},
			InfraCluster:   &ClusterScope{ProxmoxCluster: nameless},
			ProxmoxMachine: machine(),
		}
		require.NoError(t, scope.resolvePlacement())
		require.NoError(t, scope.validateZoneDevices())
		devices := scope.NetworkDevices()
		require.Len(t, devices, 2)
		require.Equal(t, int32(120), *devices[0].VLAN)
		require.Equal(t, "vmbr0", *devices[0].Bridge)
	})

	t.Run("an override naming a device the machine does not declare is refused", func(t *testing.T) {
		extra := cluster.DeepCopy()
		extra.Spec.ZoneConfigs[0].NetworkDevices = []infrav1.ZoneNetworkDevice{{Name: "net9", Bridge: new("vmbr-extra")}}
		scope := &MachineScope{
			Machine:        &clusterv1.Machine{Spec: clusterv1.MachineSpec{FailureDomain: "zone-a"}},
			InfraCluster:   &ClusterScope{ProxmoxCluster: extra},
			ProxmoxMachine: machine(),
		}
		require.NoError(t, scope.resolvePlacement())
		err := scope.validateZoneDevices()
		require.Error(t, err)
		require.Contains(t, err.Error(), `"net9"`)
		require.Contains(t, err.Error(), `zone "zone-a"`)
	})

	t.Run("a machine without a network has no devices and cannot be overridden", func(t *testing.T) {
		noNetwork := machine()
		noNetwork.Spec.Network = nil
		scope := newScope("zone-a", noNetwork)
		require.Nil(t, scope.NetworkDevices())
		require.Error(t, scope.validateZoneDevices())
		// A zone without device overrides asks nothing of it.
		require.NoError(t, newScope("zone-b", noNetwork).validateZoneDevices())
	})
}

func TestNewMachineScope_ZoneClient(t *testing.T) {
	k8sClient := getFakeClient(t)
	defaultClient := proxmoxtest.NewMockClient(t)
	zoneClient := proxmoxtest.NewMockClient(t)

	cluster := &infrav1.ProxmoxCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "proxmoxcluster", Namespace: "default"},
		Spec: infrav1.ProxmoxClusterSpec{
			ZoneConfigs: []infrav1.ZoneConfigSpec{
				{Zone: new("dc-a"), CredentialsRef: &corev1.SecretReference{Name: "pve-a"}},
			},
		},
	}
	infraCluster := &ClusterScope{
		client:         k8sClient,
		ProxmoxCluster: cluster,
		ProxmoxClient:  defaultClient,
		newClient: func(_ context.Context, ref *corev1.SecretReference) (capmox.Client, error) {
			require.Equal(t, "pve-a", ref.Name)
			return zoneClient, nil
		},
	}
	newScope := func(failureDomain string) (*MachineScope, error) {
		return NewMachineScope(MachineScopeParams{
			Client:         k8sClient,
			Cluster:        &clusterv1.Cluster{},
			Machine:        &clusterv1.Machine{Spec: clusterv1.MachineSpec{FailureDomain: failureDomain}},
			InfraCluster:   infraCluster,
			ProxmoxMachine: &infrav1.ProxmoxMachine{ObjectMeta: metav1.ObjectMeta{Name: "machine", Namespace: "default"}},
			IPAMHelper:     &ipam.Helper{},
		})
	}

	t.Run("a machine in a credentialed zone gets the zone's client", func(t *testing.T) {
		scope, err := newScope("dc-a")
		require.NoError(t, err)
		require.Same(t, zoneClient, scope.ProxmoxClient())
	})

	t.Run("a machine in no zone gets the ProxmoxCluster's client", func(t *testing.T) {
		scope, err := newScope("")
		require.NoError(t, err)
		require.Same(t, defaultClient, scope.ProxmoxClient())
	})

	t.Run("a machine in an undeclared zone gets no scope at all", func(t *testing.T) {
		_, err := newScope("gone")
		require.Error(t, err)
		require.Contains(t, err.Error(), `zone "gone" is not declared`)
	})

	t.Run("a machine naming the default zone on its network gets the ProxmoxCluster's client", func(t *testing.T) {
		scope, err := NewMachineScope(MachineScopeParams{
			Client:       k8sClient,
			Cluster:      &clusterv1.Cluster{},
			Machine:      &clusterv1.Machine{},
			InfraCluster: infraCluster,
			ProxmoxMachine: &infrav1.ProxmoxMachine{
				ObjectMeta: metav1.ObjectMeta{Name: "machine", Namespace: "default"},
				Spec:       infrav1.ProxmoxMachineSpec{Network: &infrav1.NetworkSpec{Zone: new(infrav1.DefaultZone)}},
			},
			IPAMHelper: &ipam.Helper{},
		})
		require.NoError(t, err)
		require.Same(t, defaultClient, scope.ProxmoxClient())
	})

	t.Run("a zone device override the machine cannot take still yields a scope", func(t *testing.T) {
		withOverride := cluster.DeepCopy()
		withOverride.Spec.ZoneConfigs[0].NetworkDevices = []infrav1.ZoneNetworkDevice{{Name: "net9", Bridge: new("vmbr-extra")}}
		scope, err := NewMachineScope(MachineScopeParams{
			Client:         k8sClient,
			Cluster:        &clusterv1.Cluster{},
			Machine:        &clusterv1.Machine{Spec: clusterv1.MachineSpec{FailureDomain: "dc-a"}},
			InfraCluster:   &ClusterScope{client: k8sClient, ProxmoxCluster: withOverride, ProxmoxClient: defaultClient, newClient: infraCluster.newClient},
			ProxmoxMachine: &infrav1.ProxmoxMachine{ObjectMeta: metav1.ObjectMeta{Name: "machine", Namespace: "default"}},
			IPAMHelper:     &ipam.Helper{},
		})
		// Deletion must still reach the zone's endpoint; only provisioning
		// stops on the recorded error.
		require.NoError(t, err)
		require.Same(t, zoneClient, scope.ProxmoxClient())
		require.Error(t, scope.ZoneDevicesError())
		require.Contains(t, scope.ZoneDevicesError().Error(), `"net9"`)
	})
}
