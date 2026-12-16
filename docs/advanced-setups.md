## Advanced Setups

To get started with CAPMOX please refer to the [Getting Started](Usage.md#quick-start) section.

## Multiple NICs

If you want to create VMs with multiple network devices,
You will need to create `InClusterPool` or `GlobalInClusterPool` to manage IPs.

here is a `GlobalInClusterPool` example:

```yaml
apiVersion: ipam.cluster.x-k8s.io/v1alpha2
kind: GlobalInClusterIPPool
metadata:
  name: shared-inclusterippool
spec:
  addresses: ${SECONDARY_IP_RANGES}
  prefix: ${SECONDARY_IP_PREFIX}
  gateway: ${SECONDARY_GATEWAY}
```

In the cluster template flavor=multiple-vlans you can define a secondary network device for the VMs.
To do that you will need to set extra environment variables along with the required ones:

```bash
# The secondary IP ranges for Cluster nodes
export SECONDARY_IP_RANGES="[10.10.10.100-10.10.10.150]"
# The Subnet Mask in CIDR notation for your node secondary IP ranges
export SECONDARY_IP_PREFIX=24
# The secondary gateway for the machines network-config
export SECONDARY_GATEWAY="10.10.10.254"
# The secondary dns nameservers for the machines network-config
export SECONDARY_DNS_SERVERS="[8.8.8.8, 8.8.4.4]"
# The Proxmox secondary network bridge for VMs
export SECONDARY_BRIDGE=vmbr2
```

### Multiple gateways
If you have multiple gateways (especially without VRF devices), you may
want to control gateway selection by inserting metrics.
For this purpose, you can add a metric annotation to your pools:

```yaml
apiVersion: ipam.cluster.x-k8s.io/v1alpha2
kind: GlobalInClusterIPPool
metadata:
  annotations:
    ipam.capmox.cluster.x-k8s.io/gateway-metric: "200"
  name: shared-inclusterippool
spec:
  addresses: ${SECONDARY_IP_RANGES}
  prefix: ${SECONDARY_IP_PREFIX}
  gateway: ${SECONDARY_GATEWAY}
```
This annotation will be used when creating a netplan definition for a VM.

The metric of the default gateway can be controlled with the proxmoxcluster definition:
```yaml
[...]
    ipv4Config:
      addresses:
      - 10.10.0.70-10.10.0.79
      gateway: 10.10.0.1
      metric: 100
      prefix: 24
```

Metrics are, like all network configuration, part of bootstrap, and will not reconcile.

#### Generate a Cluster

```bash
clusterctl generate cluster test-multiple-vlans  \
  --infrastructure proxmox \
  --kubernetes-version v1.34.11  \
  --control-plane-machine-count=1 \
  --worker-machine-count=2 \
  --flavor=multiple-vlans > cluster.yaml
```

## Dual Stack

Regarding dual-stack support, you can use the following environment variables to define the IPv6 ranges for the VMs:

```bash
# The IPv6 ranges for Cluster nodes
export NODE_IPV6_RANGES="[2001:db8:1::1-2001:db8:1::10]"
# The Subnet Mask in CIDR notation for your node IPv6 ranges
export IPV6_PREFIX=64
# The ipv6 gateway for the machines network-config.
export IPV6_GATEWAY="2001:db8:1::1"
```

If you're using cilium, be aware that cilium's helm chart requires `ipv6.enabled=true` to actually support IPv6 pod- and service networks.

## IPv6 only cluster

Clusters without IPv4 are possible, but require kube-vip to be newer than 0.7.1 (version 0.7.0 probably works, but we did not test it).

If you're using cilium, be aware that Cilium's helm chart requires `ipv6.enabled=true` to actually support IPv6 pod- and service networks.


#### Generate a Cluster

```bash
clusterctl generate cluster test-dual-stack  \
  --infrastructure proxmox \
  --kubernetes-version v1.34.11  \
  --control-plane-machine-count=1 \
  --worker-machine-count=2 \
  --flavor=dual-stack > cluster.yaml
```


## Cluster with LoadBalancer nodes

The template for LoadBalancers is for [dual stack](##dual-stack) with [multiple nics](##multiple-nics). All
environment variables regarding those need to be set. You may want to reduce the template to your usecase.

The idea is that there are special nodes for load balancing. These have an extra network card which is supposed
to be connected to the BGP receiving switches. All services exposed with the type "LoadBalancer" will take an
IP from `METALLB_IPV4_RANGE` or `METALLB_IPV6_RANGE` which will be announced to the BGP peers.

The template presupposes two bgp peers per address family (ipv4,ipv6) because this is a high availability setup.

For the routing to work, we employ source ip based routing. This does not work (reliably) without source IPs.
For this reason, all nodes are created with `ipvs` in kube-proxy. This neccesitates also setting `strictARP`,
as otherwise packets may still take wrong paths and cause reverse path filter issues.

If you require changing `METALLB_IPV{4,6}_RANGE` after a cluster has been deployed, you need to redeploy load balancer
nodes, as these variables are also used in bootstrap to establish source ip based routing.

LoadBalancer nodes are tainted and only run pods required for load balancing.

```
## -- loadbalancer nodes -- #
LOAD_BALANCER_MACHINE_COUNT: 2                                # Number of load balancer nodes
EXT_SERVICE_BRIDGE: "vmbr2"                                   # The network bridge device used for load balancing and bgp.
LB_BGP_IPV4_RANGES: "[172.16.4.10-172.16.4.20]"               # The IP ranges used by the cluster for establishing the bgp session.
LB_BGP_IPV6_RANGES:
LB_BGP_IPV4_PREFIX: "24"                                      # Subnet Mask in CIDR notation for your bgp IP ranges.
LB_BGP_IPV6_PREFIX:
METALLB_IPV4_ASN: "65400"                                     # The nodes bgp asn.
METALLB_IPV6_ASN:
METALLB_IPV4_BGP_PEER: "172.16.4.1"                           # The nodes bgp peer IP address.
METALLB_IPV4_BGP_PEER2: "172.16.4.2"                          # Backup bgp peer for H/A
METALLB_IPV6_BGP_PEER:
METALLB_IPV6_BGP_PEER2:
METALLB_IPV4_BGP_SECRET: "REDACTED"                           # The secret required to establish a bgp session (if any).
METALLB_IPV6_BGP_SECRET:
METALLB_IPV4_BGP_PEER_ASN: "65500"                            # The bgp peer's asn.
METALLB_IPV4_BGP_PEER2_ASN:                                   # Backup bgp peer's asn
METALLB_IPV6_BGP_PEER_ASN:
METALLB_IPV6_BGP_PEER2_ASN:
METALLB_IPV4_RANGE: 7.6.5.0/24                                # The IP Range MetalLB uses to announce your services.
METALLB_IPV6_RANGE:
```

#### Generate a Cluster

```bash
clusterctl generate cluster test-bgp-lb  \
  --infrastructure proxmox \
  --kubernetes-version v1.34.11  \
  --control-plane-machine-count=1 \
  --worker-machine-count=2 \
  --flavor=cilium-load-balancer > cluster.yaml
```

#### Node over-/ underprovisioning

By default our scheduler only allows to allocate as much memory to guests as the host has. This might not be a desirable behaviour in all cases. For example, one might to explicitly want to overprovision their host's memory, or to reserve bit of the host's memory for itself.

This behaviour can be configured in the `ProxmoxCluster` CR through the field `.spec.schedulerHints.memoryAdjustment`.

For example, setting it to `0` (zero), entirely disables scheduling based on memory. Alternatively, if you set it to any value greater than `0`, the scheduler will treat your host as it would have `${value}%` of memory. In real numbers that would mean, if you have a host with 64GB of memory and set the number to `300`, the scheduler would allow you to provision guests with a total of 192GB memory and therefore overprovision the host. (Use with caution! It's strongly suggested to have memory ballooning configured everywhere.). Or, if you were to set it to `95` for example, it would treat your host as it would only have 60,8GB of memory, and leave the remaining 3,2GB for the host.

## Template lookup based on Proxmox tags

Our provider is able to look up templates based on their attached tags, for `ProxmoxMachine` resources, that make use of a tag selector.

For example, you can set the `TEMPLATE_TAGS="tag1,tag2"` environment variable. Your custom image will then be used when using the [auto-image](https://github.com/ionos-cloud/cluster-api-provider-ionoscloud/blob/main/templates/cluster-template-auto-image.yaml) template.

Template selection is controlled by the `TemplateSelector` on the `ProxmoxMachine`:

- `matchTags`: the list of tags that should be used when searching for a VM template.
- `resolutionPolicy`: controls how `matchTags` are evaluated against the tags on a template. It supports two values:
  - `exact` (default): the template's tags must be an exact 1:1 match with `matchTags` (after normalisation). This preserves the behaviour from earlier releases.
  - `subset`: the template's tags must contain all of the `matchTags`, but may include additional tags.

The lookup must always result in a unique template. If no template or more than one template matches the configured tags under the chosen `resolutionPolicy`, provisioning will fail.

### Using TemplateSelector with ClusterClass

When using the provided ClusterClass (for example `cluster-class-cilium.yaml`), you can drive tag-based template selection via the `templateSelector` topology variable on the `Cluster`:

- If `templateSelector` is **not** set, the ClusterClass uses the explicit `sourceNode` / `templateID` fields on the `ProxmoxMachineTemplate` (the behaviour from earlier releases).
- If `templateSelector` **is** set, the ClusterClass injects it into all `ProxmoxMachineTemplate` resources and removes `sourceNode` / `templateID`. In this mode, templates are resolved by tags.

A `Cluster` using subset matching for tag-based template selection would set, for example:

- `spec.topology.variables.templateSelector.matchTags` to the list of tags that identify the desired templates (e.g. `capmox`, `template`, and a Kubernetes version tag), and
- `spec.topology.variables.templateSelector.resolutionPolicy` to `subset`.

With this configuration, each `ProxmoxMachineTemplate` created by the ClusterClass will use tag-based template lookup with `subset` semantics, and provisioning will only succeed if exactly one template matches the configured tags for each machine role.
## Proxmox RBAC with least privileges

For the Proxmox API user/token you create for CAPMOX, these are the minimum required permissions.

### Prerequisites

* Create a role called `Sys.Audit` with the `Sys.Audit` permission and a role called `Datastore.AllocateSpace` with the `Datastore.AllocateSpace` permission only. Apart from these roles, we only need the built-in roles.

* Create a pool for the VMs created and managed by CAPMOX (called `capi` in the example).
* Create a pool for the templates used by CAPMOX (called `templates` in the example) and assign all templates that should be accessible by CAPMOX to this pool.

### Privileges

| Path                                 | Role                    | Propagate |
| ------------------------------------ | ----------------------- | --------- |
| `/`                                  | Sys.Audit               | false     |
| `/nodes`                             | Sys.Audit               | true      |
| `/pool/capi`                         | PVEVMAdmin              | false     |
| `/pool/templates`                    | PVETemplateUser         | false     |
| `/sdn/zones/localnetwork/vmbr0/1234` | PVESDNUser              | false     |
| `/storage/capi_files`                | PVEDataStoreAdmin       | false     |
| `/storage/shared_block`              | Datastore.AllocateSpace | false     |

* In the SDN example, `1234` is the optional VLAN ID if you want to restrict the user to a specific VLAN.
* CAPMOX needs `PVEDataStoreAdmin` on a storage suitable for ISO images for cloud-init. Create a dedicated storage for this (you can use subdirectories in an existing network share for example).
* CAPMOX needs `AllocateSpace` permissions on a storage suitable for disc images. This can be shared with other users as it is only accessed indirectly by cloning/deleting VMs.
* With `Datastore.Allocate` on that storage too, a deleted VM's disk images are removed before its destroy; see [Disk images of a deleted VM](#disk-images-of-a-deleted-vm). That privilege lets the token remove any volume on the storage, other users' included.

## Proxmox TLS communication

The default behavior of the Proxmox API is to skip TLS verification when communicating with the Proxmox API,
The `PROXMOX_INSECURE` environment variable is set to `true` by default in the CAPMOX manager, to skip the verification of the TLS certificate with the Proxmox API.
```
containers:
  - name: manager
    args:
    - --leader-elect
    - --feature-gates=ClusterTopology=true
    - "--diagnostics-address=:8443"
    - "--insecure-diagnostics=false"
    - "--v=0"
    env:
    - name: PROXMOX_INSECURE
      value: "true"
```

If you want to use a certificate for communication with the Proxmox API, you can set the `proxmox-root-cert-file` flag variable to the path of the certificate file, and
set the `PROXMOX_INSECURE` environment variable to `false`.

```yaml
containers:
  - name: manager
    args:
    - --leader-elect
    - --feature-gates=ClusterTopology=true
    - "--diagnostics-address=:8443"
    - "--insecure-diagnostics=false"
    - "--v=0"
    - "--proxmox-root-cert-file=/var/lib/proxmox/certs/root-ca.pem"
    env:
    - name: PROXMOX_INSECURE
      value: "false"
    volumeMounts:
    - name: proxmox-root-cert
      mountPath: /var/lib/proxmox/certs
      readOnly: true

volumes:
  - name: proxmox-root-cert
    secret:
      secretName: proxmox-root-cert

```


## VMs moved by Proxmox HA

Proxmox HA restarts or migrates a VM without CAPMOX. A ready ProxmoxMachine is
reconciled again every `--machine-location-resync` (default
`${CAPMOX_MACHINE_LOCATION_RESYNC:=60s}`), so `status.proxmoxNode` names the
node the VM runs on now; `0` disables it. Deleting a machine finds its VM by
VMID wherever it runs.

## Disk images of a deleted VM

Proxmox VE's VM destroy only warns when it times out on a storage's lock
while removing a disk image: the image stays on the storage. Before it
destroys a stopped VM, CAPMOX therefore removes the images that the VM's
config references and that their storage lists as the VM's, through the
storage content API, whose task fails on a lock timeout. The machine keeps its
finalizer while an image remains whose removal can be retried, while a task
of the VM still runs, and while Proxmox VE does not answer a request the
removal needs. The token needs `Datastore.Allocate` on the VMs' storages for
this; without it, or when Proxmox VE refuses a request the removal needs, the
destroy removes the images as before. The images also stay for the destroy
for a template and a protected, locked, HA-managed or replicated VM. A pass
waits up to 30 seconds for its removal tasks, and the ProxmoxMachine
controller reconciles one machine at a time, so other machines wait
meanwhile.

## Control planes on separate nodes

A control plane VM is cloned onto an allowed node that holds none of its
cluster's control planes whenever such a node exists, the one with the most
reservable memory. When none of those nodes has room, the machine is refused
as when no node has room: `VMProvisionFailed`, naming the free node with the
most reservable memory, and never placed next to another control plane. Only
when every allowed node already holds one, as during a rollout surge, is it
placed on the node with the fewest. Only the control planes on the machine's
own Proxmox cluster count: zones that get the same Proxmox client count
together. Workers are spread as before.

## Retrying a failed provisioning

Some provisioning failures are fixed by a new VM. CAPMOX deletes the VM and
clones a new one under the same ProxmoxMachine, which keeps its IP address
claims and bootstrap data:

- Proxmox fails to take the bootstrap ISO: its upload or its attach.
- A Proxmox task the machine waits on fails: the clone, the configuration,
  the boot disk resize or the IP tag. A failure a new VM cannot fix, such as
  a storage that cannot grow the disk, takes every new VM before it is
  final. A failed start is retried on the same VM.
- Cloud-init fails on a worker, for example a `kubeadm join` that ends while
  the control plane is being replaced.

The condition reason is `VMProvisionRetrying`, or `TaskFailed` for a failed
Proxmox task, until the new VM is cloned. A
machine clones at most `--provision-retry-limit` new VMs (default
`${CAPMOX_PROVISION_RETRY_LIMIT:=3}` in the release manifest, `0` in the
manager without it; `0` clones none), the
first after `--provision-retry-backoff` (default
`${CAPMOX_PROVISION_RETRY_BACKOFF:=30s}`), each later one after twice the
previous wait. The annotation `provision.capmox.cluster.x-k8s.io/reprovisions`
counts them. After the last one the reason is `VMProvisionFailed`; a
MachineHealthCheck that targets the Machine then replaces it.

A bootstrap ISO Proxmox VE failed to take is the exception: once no new VM is
allowed, the same VM, which has not started, takes the ISO again. The reason
is `WaitingForBootstrapDataReconciliation` while it does, and the machine
does not fail on that error.

A VM that received its bootstrap data may have registered its Node, which
keeps the deleted VM's providerID; CAPMOX deletes that Node from the workload
cluster before it clones the new VM.

A failed cloud-init on a control plane is final: the machine may already be an
etcd member. Its control plane provider replaces it when a MachineHealthCheck
marks it unhealthy. A machine Cluster API took the providerID of keeps its VM.

## Failure Domains (Zone-Based Placement)

CAPMOX zones can be mapped to CAPI failure domains, enabling KubeadmControlPlane
to automatically distribute control plane nodes across zones and MachineDeployments
to target specific zones.

### Configuration

Add `nodes` and optionally `controlPlaneEligible` to each zone in `ProxmoxCluster.spec.zoneConfig`:

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha2
kind: ProxmoxCluster
metadata:
  name: my-cluster
spec:
  allowedNodes:
    - pve1
    - pve2
    - pve3
    - pve4
  ipv4Config:
    addresses: ["10.0.0.10-10.0.0.50"]
    prefix: 24
    gateway: "10.0.0.1"
  dnsServers: ["8.8.8.8"]
  zoneConfig:
    - zone: "rack-a"
      nodes: ["pve1", "pve2"]
      ipv4Config:
        addresses: ["10.0.1.10-10.0.1.30"]
        prefix: 24
        gateway: "10.0.1.1"
      dnsServers: ["8.8.8.8"]
    - zone: "rack-b"
      nodes: ["pve3", "pve4"]
      controlPlaneEligible: false  # workers only
      ipv4Config:
        addresses: ["10.0.2.10-10.0.2.30"]
        prefix: 24
        gateway: "10.0.2.1"
      dnsServers: ["8.8.8.8"]
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `nodes` | `[]string` | — | Proxmox nodes belonging to this zone. VMs assigned to this failure domain are scheduled only on these nodes. |
| `controlPlaneEligible` | `*bool` | `true` | Whether control plane machines may be placed in this zone. Set to `false` for worker-only zones. |
| `credentialsRef` | `SecretReference` | the cluster's client | Credentials of the Proxmox cluster backing this zone, in the shape of the ProxmoxCluster's `credentialsRef`; the Secret must be named. Machines placed in the zone are cloned, configured and deleted through that endpoint. The Secret is recorded as used by the ProxmoxCluster and finalized, like the cluster's own, and is released when the zone or the reference is removed from the spec; see [Credentials Secrets](#credentials-secrets). |
| `templateSource` | `TemplateSource` | the machine's | The template the zone's machines are cloned from (`sourceNode` + `templateID`, or `templateSelector`), replacing the ProxmoxMachine's. |
| `storage` | `string` | the machine's | Target storage of the full clone for the zone's machines. |
| `pool` | `string` | the machine's | Proxmox pool the zone's machines are added to when they are cloned, replacing the ProxmoxMachine's `pool`. A change does not move the zone's existing VMs, which stay in the pool they were cloned into: replace the machines to move them. |
| `networkDevices` | `[]ZoneNetworkDevice` | the machine's | Per device name, overrides the `bridge`, `model`, `mtu`, `vlan` and `queues` of the ProxmoxMachine's device of the same name (`net0` when unnamed). Every device named here must be one the machine declares; an override naming another device keeps the zone's machines from being cloned until it is fixed. Addressing stays the machine's device configuration and the zone's IP config; `mtu` sets the Proxmox NIC only, the guest's link MTU is still the machine device's `linkMtu`. |

### One Proxmox cluster per zone

A zone may be backed by its own Proxmox cluster: give it a `credentialsRef`,
the template it holds, its storage, its pool and the bridge and VLAN its
machines attach to. The name `default` is reserved for the implicit zone, the
ProxmoxCluster itself, and is refused on a zone. A ProxmoxCluster whose zones
all carry a `credentialsRef` needs no `credentialsRef` of its own; every
Machine of such a cluster must then carry a `failureDomain`
(KubeadmControlPlane sets one, a MachineDeployment only when told to), since a
machine outside every zone has no endpoint to be reached through and its
reconcile fails until it has one. Node names must be unique across the zones'
Proxmox clusters: the scheduler counts a cluster's machines per node name.

```yaml
  zoneConfig:
    - zone: "dc-a"
      nodes: ["pve-a1", "pve-a2"]
      credentialsRef:
        name: pve-a-credentials
      templateSource:
        sourceNode: pve-a1
        templateID: 9000
      storage: ceph-a
      pool: capi-a
      networkDevices:
        - name: net0
          bridge: vmbr1
          vlan: 110
      ipv4Config:
        addresses: ["10.0.1.10-10.0.1.30"]
        prefix: 24
        gateway: "10.0.1.1"
      dnsServers: ["10.0.1.1"]
    - zone: "dc-b"
      nodes: ["pve-b1", "pve-b2"]
      credentialsRef:
        name: pve-b-credentials
      templateSource:
        sourceNode: pve-b1
        templateID: 9000
      storage: ceph-b
      pool: capi-b
      networkDevices:
        - name: net0
          bridge: vmbr1
          vlan: 120
      ipv4Config:
        addresses: ["10.0.2.10-10.0.2.30"]
        prefix: 24
        gateway: "10.0.2.1"
      dnsServers: ["10.0.2.1"]
```

A zone's `dnsServers` are the nameservers its machines' guest network
configuration carries; a machine in no zone carries the ProxmoxCluster's.

Do not remove a zone that still has machines, and do not delete a zone's
credentials Secret before them. Once any zone carries its own credentials, a
machine whose zone is no longer declared is not reconciled or deleted at all
(its VM would otherwise be looked up, or deleted, on the wrong Proxmox
cluster): it waits until the zone is declared again.

### How it works

When `zoneConfig` entries include a `nodes` field, the cluster controller populates
`status.failureDomains` on the ProxmoxCluster. The CAPI Cluster controller copies
these to `Cluster.status.failureDomains`, and KubeadmControlPlane uses them to
distribute control plane replicas round-robin across eligible zones.

For workers, set `failureDomain` on MachineDeployments to pin them to a specific zone:

```yaml
apiVersion: cluster.x-k8s.io/v1beta2
kind: MachineDeployment
metadata:
  name: workers-rack-a
spec:
  clusterName: my-cluster
  replicas: 3
  template:
    spec:
      clusterName: my-cluster
      failureDomain: "rack-a"
      # ...
```

Each zone gets its own IPAM pool (e.g. `my-cluster-rack-a-v4-icip`). Machines
assigned to a zone receive IP addresses from that zone's pool automatically.

### Behavior without zones

When no `zoneConfig` entries are present, `status.failureDomains` is not set.
KubeadmControlPlane does not perform failure domain placement. Existing clusters
without zones continue to work exactly as before.

### Limitations

- Zones without a `nodes` list appear as failure domains but do not restrict VM placement
  to specific Proxmox nodes. The IPAM pool selection still works per-zone.

## Credentials Secrets

A ProxmoxCluster records itself as a user of every credentials Secret it reads,
its own `credentialsRef` and each zone's, and puts the finalizer
`proxmoxcluster.infrastructure.cluster.x-k8s.io/secret` on it, so that the Secret
cannot be deleted while machines are reached through it. Several ProxmoxClusters
may use one Secret. How the use is recorded depends on where the Secret is:

| The Secret is in | Recorded as | When its last ProxmoxCluster is deleted |
|------------------|-------------|------------------------------------------|
| the ProxmoxCluster's namespace | an owner reference | the finalizer is removed and the Secret is deleted with the cluster |
| another namespace | the label `user.proxmoxcluster.infrastructure.cluster.x-k8s.io/<ProxmoxCluster UID>` | the finalizer is removed and the Secret stays |

A Secret of its own namespace that a ProxmoxCluster no longer reads when it is
deleted, because its reference changed, loses the owner reference with the
finalizer and is not deleted with the cluster.

A Secret used both from its own namespace and from another is kept while any of
them uses it: the owner reference of a ProxmoxCluster that is deleted while
another user remains is removed, and the Secret is then not deleted with it.

A Secret of another namespace gets no owner reference, because an owner
reference cannot cross namespaces: Kubernetes deletes an object whose owner it
does not find in the object's own namespace. Such a Secret belongs to whoever
created it, and is theirs to delete.

When a ProxmoxCluster of another namespace starts to use a Secret, the owner
reference of a ProxmoxCluster that no longer uses it is removed, so that the
Secret is not deleted with that cluster: one that no longer exists, or one that
is being deleted and has released the Secret. A ProxmoxCluster that is being
deleted and still has machines keeps its owner reference until it releases the
Secret.

Only ProxmoxClusters count as users: an owner reference of another kind does
not keep the finalizer. A user label names its ProxmoxCluster by UID, so it does
not follow a ProxmoxCluster that is created again, by a restore for example, and
it stays when a ProxmoxCluster is removed without its finalizer running. When no
ProxmoxCluster has the UID of a label, remove the label by hand, and the
finalizer too if no other label or ProxmoxCluster owner reference is left.

A Secret of another namespace that an earlier version made the ProxmoxCluster an
owner of is already marked for deletion, unless a ProxmoxCluster of its own
namespace owned it too, and Kubernetes removes it when its last user releases
it. The owner references are replaced with labels, but the mark cannot be taken
back: create the Secret again once it is gone.

The owner reference is replaced on the Secrets a ProxmoxCluster reads. A Secret
of another namespace that it stopped reading under the earlier version, a
zone's whose zone was dropped, keeps its owner reference and the finalizer:
remove both by hand.

## Custom Allowed Nodes for ProxmoxMachine

Previously, the Proxmox nodes that will host the Machines are defined in `ProxmoxCluster.spec.allowedNodes`, that config restrict us from placing some set of machines into some specific nodes.
Now, you can also define and override the `allowedNodes` in the ProxmoxMachine, to do so:

```diff
kind: ProxmoxMachineTemplate
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
metadata:
  name: "test-control-plane"
spec:
  template:
    spec:
       sourceNode: "pve"
       templateID: 1000
       format: "qcow2"
       full: true
+      allowedNodes: ["pve-1", "pve-3", "pve-4"]
```

With the following config, you can override what has been set in the Proxmox Cluster, and also you have more flexibility for example you can have a custom allowed Nodes per Machine Deployments.

## Custom Default Network IP Pool for ProxmoxMachine

In `v1alpha2`, `network.default` / `network.additionalDevices` were replaced by
`network.networkDevices`, and `ipv4PoolRef` / `ipv6PoolRef` were replaced by `ipPoolRef`.

Important: pool references are **additive**.

- `defaultIPv4` / `defaultIPv6` attach addresses from the selected cluster zone (default zone if `network.zone` is not set).
- `networkDevices[].ipPoolRef` adds more addresses from the listed pools.

If both are configured on the same NIC, that NIC receives multiple addresses (one per configured pool reference).

### Example: additive pools on `net0`

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha2
kind: ProxmoxMachineTemplate
metadata:
  name: "test-control-plane"
spec:
  template:
    spec:
      network:
        networkDevices:
          - name: net0
            bridge: ${BRIDGE}
            defaultIPv4: true
            ipPoolRef:
              - apiGroup: ipam.cluster.x-k8s.io
                kind: GlobalInClusterIPPool
                name: shared-inclusterippool
```

### Avoiding this behavior

If you want only one address source for the primary NIC, configure and select a dedicated zone:

1. Define `spec.zoneConfig` on `ProxmoxCluster`.
2. Set `spec.template.spec.network.zone` on `ProxmoxMachineTemplate`.
3. Do not add extra `ipPoolRef` entries on that NIC unless you explicitly want additional IPs.

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha2
kind: ProxmoxCluster
spec:
  dnsServers: [8.8.8.8]
  ipv4Config:
    addresses:
      - 10.0.0.10-10.0.0.50
    prefix: 24
    gateway: 10.0.0.1
  zoneConfig:
    - zone: "my-zone"
      ipv4Config:
        addresses:
          - 10.0.1.10-10.0.1.50
        prefix: 24
        gateway: 10.0.1.1
      dnsServers: [8.8.8.8]
---
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha2
kind: ProxmoxMachineTemplate
spec:
  template:
    spec:
      network:
        zone: "my-zone"
        networkDevices:
          - name: net0
            bridge: ${BRIDGE}
            defaultIPv4: true
```

## Notes

* Clusters with IPV6 only is supported.
* Multiple NICs & Dual-stack setups can be mixed together.
* If you're looking for more customized setups, you can create your own cluster template and use it with the `clusterctl generate cluster` command, by passing it `--from yourtemplate.yaml`.

## API Reference

Please refer to the API reference:
* [CAPMOX API Reference](https://doc.crds.dev/github.com/ionos-cloud/cluster-api-provider-proxmox).
