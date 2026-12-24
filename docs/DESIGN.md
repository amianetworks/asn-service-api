# ASN Service API Design

> Interface contract between the ASN framework and service implementations.  
> Covers: call sequencing, re-entrancy, state machines, and implementation obligations.
>
> For per-method details, see inline comments in the respective package files.

---

## Open Items

Issues not yet resolved in the current API design. These must be decided before the affected surfaces are considered stable.

| # | Area | Item | Status |
|---|---|---|---|
| 1 | §5.1 Config op callbacks | Whether `ASNServiceController.AddConfigOps / UpdateConfigOp / DeleteConfigOps` are invoked at all is under discussion. The alternative: drop controller-side callbacks entirely and let config op errors propagate from the node directly to `Malfunctioning`, consistent with how `Start()` errors are handled. | Under discussion |

---

## Table of Contents

1. [Architecture Overview](#1-architecture-overview)
2. [Package Organization](#2-package-organization)
3. [Object Relationships](#3-object-relationships)
4. [State Management](#4-state-management)
5. [Controller Side — `capi`](#5-controller-side--capi)
6. [Service Node Side — `snapi`](#6-service-node-side--snapi)
7. [Config Ops](#7-config-ops)
8. [Ops Commands](#8-ops-commands)
9. [Cross-Service Data Sharing](#9-cross-service-data-sharing)
10. [IAM](#10-iam)
11. [Databases](#11-databases)
12. [Implementation Checklist](#12-implementation-checklist)

---

## 1. Architecture Overview

ASN is a distributed control-plane framework with a fixed topology: **one Controller** (management plane) paired with **N Service Nodes** (data plane). Services are loaded as **`.so` shared libraries** at runtime.

```mermaid
graph TD
    subgraph Framework["ASN Framework"]
        C["ASN Controller (single instance)<br/>impl: ASNController<br/>calls: ASNServiceController"]
        N["ASN Service Node ×N (one per node)<br/>impl: ASNServiceNode<br/>calls: ASNService"]
        C -->|manages N nodes| N
    end
```

The framework owns all topology (networks, nodes, groups); services observe and annotate it. Services do not communicate through the framework's network layer — intra-node cross-service data exchange uses the Shared Data mechanism (§9).

---

## 2. Package Organization

| Package | Path Suffix | Role |
|---|---|---|
| `capi` | `/controller` | Controller-side interfaces and structs |
| `snapi` | `/servicenode` | Service-node-side interfaces and structs |
| `commonapi` | `/common` | Shared enums, structs, DB/log abstractions |
| `iam` | `/iam` | IAM interface |
| `log` | `/log` | Logger interface (runtime, API, entity and performance text logs) and structured log records |

---

## 3. Object Relationships

```mermaid
graph LR
    subgraph SVC["SERVICE-IMPLEMENTED"]
        SC[ASNServiceController]
        S[ASNService]
    end
    subgraph FW["FRAMEWORK-PROVIDED"]
        AC[ASNController]
        SN[ASNServiceNode]
    end
    AC -->|lifecycle| SC
    SC -->|calls| AC
    SN -->|lifecycle| S
    S -->|calls| SN
```

| Interface | Implemented by | Consumed by |
|---|---|---|
| `ASNController` | Framework | `ASNServiceController` |
| `ASNServiceController` | Service | Framework |
| `ASNServiceNode` | Framework | `ASNService` |
| `ASNService` | Service | Framework |
| `iam.Instance` | Framework | `ASNServiceController` via `GetIAM()` |

Both `ASNServiceController` and `ASNService` expose a `StaticResource` sub-interface callable **before** `Init()`.

---

## 4. State Management

### Node States (`commonapi.NodeState`)

Framework-owned; services cannot set it directly.

| Value | Constant | Meaning |
|---|---|---|
| `0` | `NodeStateUnregistered` | Never successfully registered |
| `1` | `NodeStateOffline` | Registered but unreachable |
| `2` | `NodeStateOnline` | Connected and reachable |
| `3` | `NodeStateMaintenance` | Online but in maintenance mode |

#### Node State Transition Diagram

```mermaid
stateDiagram-v2
    [*] --> Unregistered
    Unregistered --> Offline : register
    Offline --> Online : heartbeat
    Online --> Offline : disconnect
    Online --> Maintenance : enter maintenance
    Maintenance --> Online : exit maintenance
    Maintenance --> Offline : disconnect
```

First-time registration always lands in `Offline`. Subsequent heartbeats drive transitions between `Offline`, `Online`, and `Maintenance`. The framework broadcasts every state change via `SubscribeNodeStateChanges()`.

#### Per-State Capabilities

| | Unregistered | Offline | Online | Maintenance |
|---|---|---|---|---|
| Register node | ✓ | — | — | — |
| Subscribe to node stream | — | ✓ (required) | — | — |
| Send service commands (Start / Stop / Reset) | — | — | ✓ | ✓ |
| Send service ops (`SendServiceOps`) | — | ✗ `NodeDisconnected` | ✓ | ✓ |
| Send config ops | — | ✗ `NodeDisconnected` | ✓ | ✓ |
| Receive `NodeStateChange` events | — | ✓ | ✓ | ✓ |

**Side effect on going `Offline`:** The framework immediately sets every loaded service on that node to `ServiceStateUnavailable`. All in-flight ops return `FrameworkErrNodeDisconnected`.

**`SubscribeNodeStateChanges`** — one-shot; a second call errors. Delivers an initial snapshot of the service's nodes, then incremental changes. The channel is never closed during normal operation. Delivery is best effort: a change that finds the channel full is dropped, so a service reconciles at start and periodically.

Every `NodeStateChange` has a `Kind`; a consumer branches on it and ignores kinds it does not know. Every kind also sets `NetworkID` and `RootNetworkID`, the node's network and its root (for `ChangeKindRootNetworkDeleted`, both the deleted root).

| Kind | Fields | Meaning |
|---|---|---|
| `ChangeKindState` | `NodeState`, `FrameworkError`, `ServiceState`, `ServiceError` | Connectivity or this service's state changed (the only kind in the snapshot). |
| `ChangeKindNodeDeleted` | `NodeID` | The node was deleted; `NetworkID` / `RootNetworkID` are where it was. |
| `ChangeKindNodeServiceRemoved` | `NodeID` | This service left the node's record (before its deb is purged). |
| `ChangeKindNodeMoved` | `NodeID`, `FromNetworkID`, `FromRootNetworkID` | The node moved between networks; `NetworkID` / `RootNetworkID` are after the move, `FromNetworkID` / `FromRootNetworkID` before (roots equal within a root). |
| `ChangeKindRootNetworkDeleted` | — | A root network (`NetworkID`, `RootNetworkID`) was deleted (sent to every service). |
| `ChangeKindNodeTask` | `NodeID`, `TaskSlot`, `Task` | One of this service's task slots on the node was filled or cleared (`Task` nil). |
| `ChangeKindNodeAutoUpgrade` | `NodeID`, `AutoUpgrade` | The node's auto-upgrade switch changed (sent to every service on the node; no actor). |

Changes describe the record, not the host. The task slots and `Node.AutoUpgrade` are not in the snapshot; read them when subscribing.

---

### Service States (`commonapi.ServiceState`)

Tracked independently per node. The framework owns all transitions; the service influences them only through return values from `Init()`, `Start()`, `Stop()`, and config op methods.

| Value | Constant | Meaning |
|---|---|---|
| `0` | `ServiceStateUnavailable` | `.so` not loaded on this node |
| `1` | `ServiceStateUninitialized` | `.so` loaded; `Init()` not yet called or failed |
| `2` | `ServiceStateInitialized` | `Init()` succeeded; waiting for start |
| `3` | `ServiceStateConfiguring` | `Start()` in progress (transient) |
| `4` | `ServiceStateRunning` | `Start()` succeeded; fully operational |
| `5` | `ServiceStateMalfunctioning` | Fatal error; must be explicitly restarted |

#### Service State Transition Diagram

```mermaid
stateDiagram-v2
    direction TB
    [*] --> Unavailable

    Unavailable --> Uninitialized : load .so

    Uninitialized --> Initialized : Init ok
    Uninitialized --> Uninitialized : Init fail

    Initialized --> Unavailable : cluster registration fail
    Initialized --> Configuring : StartService
    Initialized --> Uninitialized : ResetService (new instance)

    Malfunctioning --> Configuring : StartService

    Configuring --> Running : Start ok
    Configuring --> Malfunctioning : Start fail or timeout
    Configuring --> Initialized : StopService
    Configuring --> Configuring : ErrRestartNeeded

    Running --> Configuring : update config
    Running --> Initialized : StopService, or connection fail with auto-stop yes
    Running --> Malfunctioning : runtimeErrChan, ops fail, or connection fail with auto-stop no

    Malfunctioning --> Initialized : StopService succeeds
    Malfunctioning --> Malfunctioning : StopService fails
    Configuring --> Uninitialized : ResetService (new instance)
    Running --> Uninitialized : ResetService (new instance)
    Malfunctioning --> Uninitialized : ResetService (new instance)
```

**`Init()` is triggered automatically** by the framework after `.so` load. `Uninitialized` is a stable state only when `Init()` fails — `Init()` failure does **not** produce `Malfunctioning`; the service stays retryable via `ResetService`.

**Cluster mode registration**: In cluster mode, a freshly `INITIALIZED` service registers with the controller before the first `Start()`. Registration failure returns the service to `UNAVAILABLE`.

**Auto-start**: Services may be configured to start automatically after initialization (and registration in cluster mode), or wait for an explicit `StartService` command.

**Connection fail behavior** depends on the service's `auto-stop` configuration:
- `auto-stop=yes` — service cleanly stops → `INITIALIZED` (ready to restart on reconnection)
- `auto-stop=no` — service stays running; errors eventually surface via `runtimeErrChan` → `Malfunctioning`

**Reset (new instance, no reload)**: The framework calls `Stop()` if the service is up, then `Finish()`, then takes a new instance from `NewASNService()` and calls its `Init()`. When the service is auto-started and has a config, it calls `Start()` as well. The result is `Initialized` (or `Running` / `Malfunctioning` after the auto-start), or `Uninitialized` if `Init()` fails. The `.so` is **not** reloaded: Go cannot unload or reload a loaded plugin, so the package-level state of the service (package variables, `init()` side effects, registrations made at package level) stays as the previous instance left it. A `.so` replaced on disk takes effect only at the next Service Node start. `Init()` must therefore work when called again in the same process after `Finish()`.

#### Per-State Capabilities

The table below answers: *when the service is in state X, which framework operations are allowed?*

| Operation | Unavailable | Uninitialized | Initialized | Configuring | Running | Malfunctioning |
|---|---|---|---|---|---|---|
| `CreateNode` (load + Init) | ✓ | — | — | — | — | — |
| `DeleteNode` (unload) | ✓ | ✓ | ✓ | ✓ (stops first) | ✓ (stops first) | ✓ (stops first) |
| `StartService` | — | — | ✓ | — | — | ✓ |
| `StopService` | — | — | — | ✓ | ✓ | ✓ |
| `ResetService` (new instance) | — | ✓ | ✓ | ✓ | ✓ | ✓ |
| `StartService` with updated config (hot-reload) | — | — | — | ✓ | ✓ | ✓ |
| `SendServiceOps` / `ApplyServiceOps` | ✗ | ✗ | ✗ | ✗ | **✓ only** | ✗ |
| `AddConfigOps` | ✗ | ✗ | ✗ | ✗ | **✓ only** | ✗ |
| `UpdateConfigOp` | ✗ | ✗ | ✗ | ✗ | **✓ only** | ✗ |
| `DeleteConfigOps` | ✗ | ✗ | ✗ | ✗ | **✓ only** | ✗ |

`✗` returns `FrameworkErrServiceStateNotAllowed`. `—` means the operation is silently skipped or is inapplicable (not an error).

**Critical rule:** `ApplyServiceOps` and all three config op methods (`AddConfigOps`, `UpdateConfigOp`, `DeleteConfigOps`) are only dispatched to a service node when that service is in `Running`. Any other state produces `FrameworkErrServiceStateNotAllowed` in the `OpsResponse`.

#### State Transition Reference

| From | To | Trigger |
|---|---|---|
| `Unavailable` | `Uninitialized` | `.so` loaded (after `CreateNode` on an online node, or at registration); `Init()` auto-triggered |
| `Uninitialized` | `Initialized` | `Init()` returns `nil` |
| `Uninitialized` | `Uninitialized` | `Init()` returns error (stays; retryable via `ResetService`) |
| `Initialized` | `Unavailable` | Cluster mode: registration to controller fails |
| `Initialized` | `Configuring` | `StartService` dispatched (explicit or auto-start after init / registration) |
| `Malfunctioning` | `Configuring` | `StartService` dispatched |
| `Configuring` | `Running` | `Start()` returns `nil` |
| `Configuring` | `Malfunctioning` | `Start()` returns non-`ErrRestartNeeded` error, or start timeout |
| `Running` | `Configuring` | Update config command received; `Start(newConfig)` dispatched (hot-reload or after `Stop()`) |
| `Configuring` | `Configuring` | `Start()` returns `ErrRestartNeeded` → framework calls `Stop()` then `Start()` again (no re-`Init()`) |
| `Running` | `Malfunctioning` | `runtimeErrChan` receives a value |
| `Running` | `Malfunctioning` | Any config op method returns error |
| `Running` | `Malfunctioning` | `Stop()` times out or returns error |
| `Running` | `Malfunctioning` | Connection fail with `auto-stop=no` |
| `Running` | `Initialized` | Connection fail with `auto-stop=yes` (service cleanly stopped) |
| `Configuring` | `Initialized` | `StopService` succeeds |
| `Running` | `Initialized` | `StopService` succeeds |
| `Malfunctioning` | `Initialized` | `StopService` succeeds |
| `Malfunctioning` | `Malfunctioning` | `StopService` fails (stays) |
| Any loaded state | `Uninitialized` | `ResetService`: `Stop()` if up → `Finish()` → new instance from `NewASNService()` (no `.so` reload) → `Init()`; then `Initialized`, or stays `Uninitialized` if `Init()` fails; auto-start follows as after load |
| Any | `Unavailable` | `DeleteNode` (unload) |

#### `ErrRestartNeeded` Semantics

When `Start()` returns `ErrRestartNeeded`, the framework interprets this as "hot-reload is not supported for this config delta." It automatically executes `Stop()` → `Start(newConfig)` — **without calling `Init()` again** — and the service stays in `Configuring` throughout. The net result is `Configuring → Running` or `Configuring → Malfunctioning` as usual; the intermediate stop is transparent to the caller.

---

### Config Source (`commonapi.ServiceSource`)

`Node.ServiceInfo.ConfigSource` — origin of a node's active config:

| Constant | Meaning |
|---|---|
| `ServiceConfigSourceNode` | Config set directly on the node |
| `ServiceConfigSourceNodeGroup` | Config inherited from the node's group |

---

## 5. Controller Side — `capi`

### 5.1 ASNServiceController

Lifecycle order (see `controller/service.go` for per-method contracts):

```
StaticResource()             any time; re-entrant
  ├─ Version()
  ├─ CLICommands(cli)
  ├─ Catalog()               read and validated at load; an invalid catalog refuses the plugin
  └─ WebHandler()

Init(asnController)          once; not re-entrant
Start(config)                after Init; sequential; repeatable

  ├─ HandleMessageFromNode() after Init; concurrent
  ├─ AddConfigOps()          after Init; concurrent       ⚠ see Open Item #1
  ├─ UpdateConfigOp()        after Init; concurrent       ⚠ see Open Item #1
  ├─ DeleteConfigOps()       after Init; concurrent       ⚠ see Open Item #1
  ├─ GetMetricsTemplate()    after Start; concurrent; bounded to 3 s
  ├─ GetMetrics()            after Start; concurrent; bounded to 3 s
  └─ OnDataDemand()          after Start; sequential

Stop()                       idempotent
Finish()                     once; after Stop
```

### 5.2 ASNController

All methods goroutine-safe after `Init()`. See `controller/asn.go` for the full API.

**Node tasks.** `CreateNode`, `JoinNode`, `UpgradeNode` and `DeleteNode` answer the host half with one `HostResult`: `HostActionNone` (nothing to do), `HostActionTask` (ASN runs a node task, sent or queued: `Task`) or `HostActionScript` (a script runs on the host: `Token`). Task or script depends only on the node (`Node.TaskCapable`), never on a failure. `CreateNode` only creates; `JoinNode` adds the service to a node by ID. `UpgradeNode` upgrades `asnsn` and the calling service's deb, queued like an install when the node is offline or busy; `ServiceInfo.UpgradeAvailable` tells beforehand whether it would do anything. Every package task restarts `asnsn` and all services on the node.

**Task status.** `JoinNode` and `UpgradeNode` return a `HostTask.RequestID`. The service follows it through `ServiceInfo.PendingTask` (queued), `RunningTask` (sent) and `LastRequest` (ended); the request is over when `LastRequest.RequestID` equals it. `LastTask` holds the last task of any actor that restarted the node; another actor's task carries no `RequestID` and shows as `upgrade`, `install`, or `restart`, naming no actor, service, or package. Status is `OK` or `Failed`; the cause is for an ASN operator.

**Auto-upgrade.** `SetNodeAutoUpgrade` sets a node-wide switch that any service on the node, or an ASN operator, may change. With it on, the controller upgrades the whole node to the builds it serves, as long as the node is inside the controller's version window or below it (so nodes follow the controller across a line), one attempt per target version set (`Node.AutoUpgradeHeld` after a failure); every service on the node restarts. A node above the window (newer than the controller) is never upgraded automatically.

**Logs.** `InitLogger` returns the service's text loggers: `R` runtime, `A` API, `E` entity, `P` performance (a file only). Structured records go through `StructuredLogAPI`: the entity log (`log.EntityLog`: subject, operation, object, result, the service's tags and fields) and the API log (`log.APILog`), written and read by the service, kept by ASN apart from other services' records and from the operation audit, for the controller's retention, also after the service is removed. The operation audit (`AuditAPI`) stays the cross-service record operators review.

**Capabilities.** `ASNController` embeds `LabelsAPI` (`controller/labels.go`), `AuditAPI` (`controller/audit.go`), `EventsAPI` (`controller/events.go`), `CollectionAPI` (`controller/collection.go`), `NodeAPI` (`controller/node.go`) and `StructuredLogAPI` (`controller/structuredlog.go`). A service writes its own namespace: its audit records, event points of the items its catalog declares, its event rules, notify rules and contact groups. It reads its own namespace and the framework's (`asn`) where the data is about its own nodes: `asn` rules bound to it, `asn` incidents of its nodes, host metrics, logs, log, sFlow and capture switches and risk of its nodes. Event lists read several namespaces at once (`Services`; its own and `asn` in one sorted, paged list); `asn` incidents of rules on `asn.audit` are not read by a service that is not super. Rule, incident, notify rule and contact group lists take conditions (data items, keyword, levels, built in, nodes, contact group); references to labels, nodes, event rules and contact groups are `Ref{ID, Name}`; rules, notify rules, contact groups, labels and log parsers carry read-only `Writable` and `Deletable` (incidents `Resolvable`), set with the checks the write makes, beside the reference counts that explain them; incidents, audit records and log records carry their node's name, and `GetNodesByIDs` reads up to 1000 nodes at once. `ListDeliveries` reads the sends of its notify rules, in several namespaces at once as the other event lists do; `ExportIncidents` and `ExportAuditRecords` write what `ListIncidents` and `ListAuditRecords` read as CSV or JSON lines. Audit reads also select by subjects (`SubjectIDs`, any of them), by account names (`Usernames`), by devices (`DeviceIDs`) and by `Tags`, the service's own dimensions: with exactly one service in `Services`, keys that service declares in its audit catalog; `AuditSummary.ByTag` counts by each of them. A record of a root or node the service has just deleted (within 10 minutes) is still written on that root. A service marked super in the framework's configuration reads and writes every namespace and node. Lists are paged by `iam.Page`, one rule for all (any `Offset`, `Limit` 0 for no limit, `total` before paging): configuration lists are uncapped; record lists (audit records, structured logs, log lines, incidents, deliveries) take `Limit` 1–500 and name their depth or total caps.

**Catalog.** `StaticResource().Catalog()` declares the service's display, grouping, configuration schema, data items, audit catalog (with the audit tag keys it is queried by, at most 8, each with display names and optionally up to 64 values to offer, checked at load) and default rules (`controller/catalog.go`). The catalog does not name the service: the framework knows it by the name it loaded the plugin with. Items are declared by source (no `.`) and stored and shown as `<service>.<source>`; on the service API a service names its own items by source and every other item in full, gets its own items back by source and its own namespace as an empty `Service`. Event points are checked against the declared items. An item declares the fields and tags its incidents carry as detail (`Detail`), for every rule on it; an enum value carries display names (`CatalogEnumValue`). Default rules (`DefaultRule`, with display names and descriptions that rules and incidents read back) are installed enabled, once per root of the service's nodes, or once for the platform when they read an item declared `Platform` (points written with no root), and cannot be deleted. A rule has no scope of its own: it belongs to a root or to the platform (`RootID`). An item declared on demand is produced only while enabled rules read it: the framework calls `OnDataDemand` with the full set after `Start` and on every change.

**Metrics.** `GetMetricsTemplate(target)` and `GetMetrics(target, window)` take a network or a node (`MetricsTarget`). A template may declare windows (`1h`, `24h`, `7d`) and a default; a data call names one of them or none. `GetServiceMetricsTemplate` and `GetServiceMetrics` read another provider, `asn` (the framework's overview) included; a node target needs the caller's node unless super. A service that is not super reads `asn` over its own view: the nodes it is on, and the incidents `ListIncidents` reads with `Services` `["", "asn"]` and `NodeIDs` those nodes; node counts, top lists, incident counts and risk agree with that list.

**Acting for another service.** The cross-service methods (service lifecycle, ops, config ops, node configuration, node groups) take `serviceName` first: empty is the caller; another loaded service needs a super caller. The audit records the service acted for and the calling one.

**Root networks.** A service may create, rename, and delete root networks (for example one per tenant), change the members of any root's admin group (one per root, created and deleted with the root by ASN, and shared by every service and by ASN operators), move its nodes between roots, and list networks with a filter. These methods act on any root network, the default root included, except that a service can neither delete nor rename the default root. Deleting a root deletes every node in it, of every service; hosts are not cleaned up. A root given the configured default-root name may become the default root; check `Network.DefaultRoot` after creating one.

---

## 6. Service Node Side — `snapi`

### 6.1 ASNService

Lifecycle order (see `servicenode/service.go` for per-method contracts):

```
StaticResource()              any time; re-entrant
  ├─ Version()
  └─ SharedData()

Init(asnServiceNode)          once; not re-entrant
Start(config)                 after Init; sequential; repeatable → runtimeErrChan

  ├─ ApplyServiceOps()        after Start; explicitly concurrent
  ├─ AddConfigOps()           after Start; concurrent
  ├─ UpdateConfigOp()         after Start; concurrent
  ├─ DeleteConfigOps()        after Start; concurrent
  ├─ OnQuerySharedData()      after Init; concurrent
  └─ OnSubscribeSharedData()  after Init; concurrent

Stop()                        idempotent
Finish()                      once; after Stop
```

### 6.2 ASNServiceNode

All methods goroutine-safe after `Init()`. See `servicenode/asn.go` for the full API.

### 6.3 Packet capture and interface counters

A service that needs packets declares `PacketCapture` in its catalog. The capture runs
per node while an operator enables it (`CollectionAPI.SetNodeCapture`) and a service
installed on the node declares the need. It is bounded by windows, not by the line
rate: one window of `Window` every `Interval` (200 ms every second by default), at most
`MaxPackets` packet headers (30000) of `SnapLen` bytes (128) per window and interface,
sampled evenly in the kernel. `SnapLen` is at most `CaptureSnapLenMax` (2048) and
`MaxPackets` at most `CaptureMaxPacketsMax` (100000), with `MaxPackets × SnapLen` at most
`CaptureWindowBytesMax` (25,600,000) after the defaults; a setting over it is refused,
neither value is shrunk. The fields of `PacketMeta` come from the outermost headers
(tunnels are not decoded); `CaptureWindow.Headers` holds each packet from byte 0 of its
Ethernet frame. `SubscribeCapture` delivers one `CaptureWindow` per window
and interface; every subscriber gets the same read-only window, and a subscriber whose
channel is full loses that window rather than slowing the capture. Counts scale by the
window's `SampleRate`; `NICPackets` and `NICBytes` are exact. The `dcube` backend
captures at XDP, before XDP programs drop, keeping the first `MaxPackets` packets of a
window (`SampleRate` 1) and ending the window when it has them.

The filter is a subset of the pcap syntax: `[not] [proto] tcp|udp|icmp|icmp6`,
`[src|dst] host <ip>`, `[src|dst] net <cidr>`, `[src|dst] port <n>`, `vlan <id>`, `ip`,
`ip6`, joined with `and`, `or`, `not` and parentheses.

`SubscribeNetCounters` reads the node's interface counters (`/proc/net/dev`) at an
interval of 1 s to 1 h.

---

## 7. Config Ops

Persistent, incremental configuration directives stored per node or node group. Complement the monolithic YAML config passed to `Start()`.

### Data Flow

```mermaid
sequenceDiagram
    participant C as Controller
    participant F as Framework
    participant SN as Service Node

    C->>F: ASNController.AddConfigOps()
    F->>F: persist
    F->>SN: ASNService.AddConfigOps()
    SN-->>F: OpsResponse
    F-->>C: OpsResponse chan
    F->>C: ASNServiceController.AddConfigOps() ⚠ Open Item #1
```

Framework persists and dispatches to nodes **before** invoking `ASNServiceController.AddConfigOps()`.

### Scoping Rules

- Scope: `ServiceScopeNodeGroup`(3) or `ServiceScopeNode`(4) only.
- Group-level ops propagate to all member nodes unless a node has direct overrides.
- `ListConfigOps` returns ops directly on the specified scope; does not traverse group→node hierarchy.
- `ConfigOp.ID` is framework-assigned; use it for `UpdateConfigOp` and `DeleteConfigOps`.
- `ConfigOp.ConfigParams` is an opaque service-defined string.

---

## 8. Ops Commands

Ephemeral, on-demand directives from controller to service nodes. Not persisted.

| Method | Dispatch | Blocking | Scope |
|---|---|---|---|
| `SendServiceOps()` | Fan-out | No | Multiple nodes via `ServiceScope` |
| `SendServiceOpsToNode()` | Point-to-point | Yes | Single node by ID |

`opCmd` and `opParams` are service-defined. Controller and service node must share per-command schemas (typically JSON-encoded structs). See `ASNController.SendServiceOps` in `controller/asn.go` for usage example.

---

## 9. Cross-Service Data Sharing

Services on the same node exchange data through the framework's local registry without network overhead.

| Model | Consumer API | Provider callback | Use case |
|---|---|---|---|
| Query (pull) | `QueryServiceSharedData` | `OnQuerySharedData` | Point-in-time snapshot |
| Subscribe (push) | `SubscribeServiceSharedData` | `OnSubscribeSharedData` | Continuous / time-series stream |

Key names and value types are service-defined and opaque to the framework — producing and consuming services must agree out-of-band. Only one active subscription per key is permitted at a time; re-subscribe only after the channel closes.

---

## 10. IAM

Obtained via `ASNController.GetIAM()`. Full API: `iam/api.go`.

### Authentication Flow

Every login is one stateful flow, whatever the credential:
`AuthFlowInit` → (optional) `AuthFlowGetChallenge` → `AuthFlowVerify`. When
`AuthFlowVerify` returns `LoginFlowMFAVerify` or `LoginFlowMFASetup`, the
login continues with `AuthFlowMfaVerify` or `AuthFlowMfaSetupInitiate` →
`AuthFlowMfaSetupConfirm`; `AuthFlowResume` re-enters MFA from an
MFA-unverified access token (`TokenVerify` reports `mfaNeeded`).

### Multi-Step Flows

| Flow | Steps |
|---|---|
| Password / code login | `AuthFlowInit` → (`AuthFlowGetChallenge` sends the code) → `AuthFlowVerify` |
| Passkey login | `AuthFlowInit(CredentialPasskey)` → `AuthFlowGetChallenge` → `AuthFlowVerify(data)` |
| Enterprise SSO login | `SsoLookup` → `AuthFlowInit(CredentialSso, email, redirectURI)` → `AuthFlowGetChallenge` (authorization URL) → IdP → `AuthFlowVerify(sso)` |
| Password recovery / change | `AccountPasswordFlowInit` → (`AccountPasswordFlowSendCode`) → `AccountPasswordFlowVerify` → `AccountPasswordFlowComplete` |
| Session hand-off | `SessionDelegateCreate` → `SessionDelegateRedeem` on the second device |
| TOTP enrollment | `TotpBind` → `TotpBindConfirm` |
| Passkey registration | `AccountPasskeyBindChallengeGet` → `AccountPasskeyBind` |
| SSO setup | `SsoConnectionSetupInit` → `SsoConnectionSetupAuthorize` → IdP → `SsoConnectionSetupComplete` (entra create / refresh: twice, around the admin consent) |

### Enterprise SSO

Staff of a customer sign in with their company's identity provider (Microsoft
Entra ID, or any OIDC IdP). IAM runs the protocol and keeps every secret; the
service owns its callback pages, its UI and what a connection means to it.

- **Terms.** An *IdP tenant* is one organization in one IdP, shared by every
  service, with the email domains proven to belong to it (by the IdP at setup
  or by a DNS TXT record). A *connection* enables one tenant in the calling
  service; it is inert until *bound* by a sign-in that proves control of the
  tenant, and routes the tenant's proven domains once enabled. A *federated
  identity* is the IdP's `(Issuer, Subject)` of one user, held by at most one
  account; `Account.FederatedIdentities` lists those of tenants bound in the
  calling service.
- **Enablement.** SSO works for a service only when IAM's `iam.yml` has
  `sso.services.<service>` (its redirect URIs and, for one-click Entra setup,
  platform apps) and unique emails. Otherwise every `Sso*` method fails
  `shared.request.feature_disabled` and `LoginMethods` omits
  `CredentialSso`; other logins are unaffected.
- **Login.** The typed email only routes to the connection: the account
  signed in is the IdP user's, so show the account actually signed in.
  `AuthFlowVerify` returns `SsoFederated` (connection, subject, `Linked`,
  `SubjectChanged`) on the call that completes the SSO credential; keep it
  until the login is `LoginFlowAuthenticated` and act on it then. An SSO login
  is not MFA-verified; the service's MFA policy applies. The flow token stays
  in the page or app that started the flow, never in a URL, and the callback
  (`code`, `state`) goes back only to that page or app; a desktop app receives
  it from a relay page over loopback or a claimed https link, never a custom
  scheme.
- **Setups.** The call that completes a setup writes at once, so the service
  completes only on the signer's confirmation, taken in the browser tab that
  received the IdP's response, never keyed by the setup token alone; it calls
  `SsoConnectionSetupAuthorize` only on the signer's action. `AdminVerified`
  of a test is evidence, not approval.
- **Membership.** IAM joins and removes nobody from the service's own
  structures. The service maps connection IDs to its objects in its own
  store, joins on `SsoFederated`, finds leavers with `SsoIdentityList`
  (`lastLoginBefore`), and offboards with `SsoEmailRelease`.
- **Accounts ASN owns.** `AccountSsoIdentityUnbind` and `SsoEmailRelease`
  act across services; both refuse a service admin (`Account.ServiceAdmin`)
  with `shared.auth.permission_denied`.

### Group → Access Model

```
Group ──members──► Account(s)
  └──accesses──► Access(name, scope, operation, TimeControl)
```

Accesses are granted at the group level. `AccountAccessList` returns all effective rules for an account derived from its group memberships.

### Network Scope

`Account.ManagedNetworks` lists the ASN networks an account may act on, from every network-type group it belongs to, computed live (never copied or cached). Every service receives the same value and grants by it only on resources it places under ASN networks; a scope covers the subtree; each service decides which operations it honors; `ServiceAdmin` keeps its full access and does not extend to other services. Manage on a root network itself comes only from that root's admin group, so its members are the root's complete list of administrators; any other network-type group holding a root grants view only, and no network-type group spans two roots. `NetworkScope.RootID` names the root of each scope. Any service may add and remove members of any root's admin group through `RootAdminGroup*Members`, one change at a time and never by replacing the list with one it keeps; added members must already be in the calling service's namespace. Service admin groups are kept by ASN and are read-only to services.

---

## 11. Databases

`InitDocDB` / `InitTSDB` return `commonapi.DocDBHandler` / `commonapi.TSDBHandler`. The API
does not depend on am.modules: records are `map[string]any`, and time-series points and
queries are the plain structs `TSPoint` / `TSQuery`.

A time-series collection is created with `TSCollOptions`: its retention, tag indexes,
whether points of the same tags and time merge, its rollups (`TSRollup`: per-window
pre-aggregates `Aggregate` reads instead of the points, per series or, with `GroupBy` and
`Keep`, grouped: the number and sum of the groups' means per window and kept tags, for a
mean of means such as the mean CPU of a root's nodes) and its series lookup (reads by tags
look up the matching series first). Options apply when the collection is created; an
existing collection gets new indexes and the series lookup from `BuildIndexes`, and new
rollups from `BuildRollups`. Rollups and the lookup change speed only, never results. Points are read with `Find` (or `Scan` and
`FindAfter` for large reads, `FindPage` for newest-first pages), counted with `Count`,
`CountBy`, `CountWindows` (per window, every window of the range) and `CountUpTo` (up to a
cap, for totals shown as "N or more"), and aggregated with
`Aggregate` (`TSAggregation`: per window and tags, optionally a second stage, ordered and
paged). Conditions (`TSCond`) are structured, never in a store's own query language; a
regular expression keeps to the subset documented on `TSCond`.

Doc records are selected with `commonapi.DocQuery`, built with `DocEq`, `DocIn`, `DocGt`,
`DocRegex`, `DocAnd` and the other `Doc*` functions. It is plain data, field for field the
query of am.modules, which validates it when a collection runs it; the framework copies it
without looking at the operators, so an operator am.modules adds needs no change here
beyond its constant and builder. The zero query is an error: `DocAll()` selects every
record, and `DocAllOf(conds...)` every record when `conds` is empty. A regular expression is
case-sensitive unless its options hold `i`. `FindRecords` takes options to sort, page and
project the records (`DocAsc`, `DocDesc`, `DocSkip`, `DocLimit`, `DocPage`, `DocFields`,
`DocOmit`), the same as the find options of am.modules, which validates them; `FindRecord`
takes `DocFields` and `DocOmit` only. The framework reads them with `DocResolveFindOptions`.

Records are changed with a `commonapi.DocUpdate`, built with `DocSet`, `DocUnset`, `DocInc`,
`DocPush`, `DocAddToSet`, `DocPull` and `DocPullWhere` and combined with `DocUpdates` (or the
`Set`/`Unset`/`Inc` methods); like `DocQuery` it is plain data, field for field the update of
am.modules, and is applied to each record as a whole. `UpdateRecord`, `ReplaceRecord` and
`DeleteRecord` act on the one record a query matches; `UpsertRecord` updates it or adds a
record when there is none, and `ReplaceOrAddRecord` replaces or adds. `CountRecords` counts
the records a query matches, and `CountRecordsUpTo` counts them up to a cap. Give the fields of an
upsert's query a unique index.

Times in records are stored as RFC 3339 strings, which do not compare in time order, so a
record to be selected or sorted by time also keeps it as a number, e.g. Unix microseconds,
and the query compares that number.

A service that wants the typed am.modules API (`docdb.Collection[T]`, `*tsdb.Point`,
`*tsdb.Query`), or an am.modules module built on it such as subscription, wraps the handlers
in its own adapter to `docdb.Database` / `tsdb.Database`. Such adapters live in the service,
never in this repository. In-App Subscription is no longer provided by the framework; a
service uses the am.modules subscription module directly with the adapted DocDB and its own
redis client from `InitRedis`.

---

## 12. Implementation Checklist

### ASNServiceController

- [ ] `StaticResource()` and sub-methods: pre-`Init()` safe, re-entrant
- [ ] `CLICommands()`: purely declarative, no side effects
- [ ] `WebHandler()`: no resource acquisition
- [ ] `Init()`: calls each `Init*` / `Get*` exactly once; no goroutines
- [ ] `Start()`: returns promptly; fully supersedes prior config
- [ ] `HandleMessageFromNode()`: guards shared state (concurrent)
- [ ] Config op callbacks: guard shared state (concurrent)
- [ ] `Catalog()`: a constant value, nil to declare none; a catalog passes `ValidateServiceCatalog` in unit tests
- [ ] `GetMetricsTemplate()`: per target (an empty template for a node target suffices); passes `ValidateMetricsTemplate` in unit tests
- [ ] `GetMetrics()`: returns from pre-computed snapshots in base units, declared keys only, for the window asked; passes `ValidateMetrics` in unit tests
- [ ] `OnDataDemand()`: returns promptly; writes the demanded items until a later set drops them (nil when nothing is on demand)
- [ ] `Stop()`: idempotent, returns promptly
- [ ] `Finish()`: releases all resources; no goroutines remain

### ASNService

- [ ] `SharedData()`: accurately declares all provided keys, or `(nil, nil)`
- [ ] `Init()`: calls each `Init*` exactly once; no goroutines
- [ ] `Start()`: idempotent; returns `ErrRestartNeeded` if hot-reload unsupported
- [ ] `runtimeErrChan`: only for unrecoverable post-start failures
- [ ] `ApplyServiceOps()`: synchronizes all shared state (explicitly concurrent)
- [ ] Config op callbacks: error only for unrecoverable failures
- [ ] `OnQuerySharedData()`: returns `ErrKeyNotFound` for undeclared keys
- [ ] `OnSubscribeSharedData()`: closes every returned channel after stream ends
- [ ] `Stop()`: idempotent, returns promptly
- [ ] `Finish()`: releases all resources; no goroutines remain

### Cross-Cutting

- [ ] `SubscribeNodeStateChanges()`: called at most once; every change handled by `Kind`, unknown kinds ignored; state reconciled at start and periodically
- [ ] `SubscribeIncidents()`: called at most once; best effort, reconciled with `ListIncidents`
- [ ] Cross-service methods: `serviceName` empty unless a super service acts for another one
- [ ] `CreateNode` / `JoinNode` / `UpgradeNode` / `DeleteNode`: every `HostResult.Action` is handled (`none` means done)
- [ ] `JoinNode` / `UpgradeNode`: a request is followed by `HostTask.RequestID` until `ServiceInfo.LastRequest` carries it; no own timeout
- [ ] `SetNodeAutoUpgrade`: called on a user's decision, not re-asserted periodically; the user is told that every service on the node restarts
- [ ] `ManagedNetworks`: honored only on network-placed resources
- [ ] `ManagedNetworks`: a scope on a root is recognized by `RootID == NetworkID`; scopes are grouped by `RootID`
- [ ] Root admin group: members added and removed one at a time, never reconciled against a list the service keeps
- [ ] `runtimeErrChan`: carries only fatal errors, not service-internal errors
- [ ] `opCmd` / `opParams` schemas: defined and shared across controller and service node
- [ ] Shared data keys and value types: agreed upon out-of-band between service teams
- [ ] Config op payload format: versioned for rolling upgrade compatibility
