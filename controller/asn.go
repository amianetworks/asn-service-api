// Copyright 2027 Amiasys Corporation and/or its affiliates. All rights reserved.

package capi

import (
	"github.com/redis/go-redis/v9"

	commonapi "asn.amiasys.com/asn-service-api/v27/common"
	"asn.amiasys.com/asn-service-api/v27/iam"
	"asn.amiasys.com/asn-service-api/v27/log"
)

// ASNController is the framework-provided handle passed to ASNServiceController.Init().
// All methods are goroutine-safe after Init() unless stated otherwise.
//
// Functional areas:
//  1. Resource initialization (Init* / Get* — one-shot, call in Init())
//  2. Available services
//  3. Service lifecycle management
//  4. Ops dispatch
//  5. Config ops dispatch
//  6. Node topology
//  7. Root networks and their admin group
//  8. Node group management
//  9. Node enrollment and node tasks
//  10. Labels, audit, events, collected data, node attributes and risk
//     (the embedded interfaces)
//  11. Service catalogs and metrics of any provider
//
// Acting for another service: the methods of areas 3, 4, 5, the node and
// node group configuration of area 6 and node group management take
// serviceName, the service acted for; empty is the calling service. Only a
// super service (service[].super in asn.conf) names another, else
// asn.service.not_super; an unknown or unloaded one is
// shared.service.not_found. The call is audited with Service the service
// acted for and Caller the calling service.
type ASNController interface {
	LabelsAPI
	AuditAPI
	EventsAPI
	CollectionAPI
	NodeAPI
	StructuredLogAPI

	// -------------------------------------------------------------------------
	// Resource Initialization
	// Must be called in Init(). All are one-shot; a second call returns an error.
	// -------------------------------------------------------------------------

	// InitLogger returns the logger for this service.
	// Call once in Init(). Default log files are named <servicename>-*.log.
	InitLogger() (*log.Logger, error)

	// InitDocDB returns a connected document database handle.
	// name scopes the DB instance; multiple names yield independent handles.
	// The framework prefixes it with the service's configured docdb db_name:
	// an empty name opens <db_name> itself, any other opens <db_name>_<name>.
	// Call once per name in Init().
	InitDocDB(name string) (commonapi.DocDBHandler, error)

	// InitTSDB returns a connected time-series database handle.
	// name scopes the DB instance; multiple names yield independent handles.
	// The framework prefixes it with the service's configured tsdb db_name:
	// an empty name opens <db_name> itself, any other opens <db_name>_<name>.
	// Call once per name in Init().
	InitTSDB(name string) (commonapi.TSDBHandler, error)

	// InitRedis returns a connected redis database handle.
	// Only one redis database handle is provided to each service.
	// Call once in Init().
	InitRedis() (*redis.Client, error)

	// InitLocker returns a cluster-wide distributed lock.
	// Call once in Init().
	InitLocker() (Lock, error)

	// GetIAM returns the IAM instance for account, group, and access management.
	// Call once in Init().
	GetIAM() (iam.Instance, error)

	// -------------------------------------------------------------------------
	// License Management
	// License related APIs.
	// -------------------------------------------------------------------------

	// IsLicenseValid determines whether the current license is valid for this service.
	IsLicenseValid() error

	// UseLicense binds or updates the license used by this service.
	UseLicense(licenseKey string) error

	// GetCurrentLicenseInfo returns the current machine's license snapshot.
	GetCurrentLicenseInfo() *LicenseInfo

	// -------------------------------------------------------------------------
	// Available Services
	// -------------------------------------------------------------------------

	// ListAvailableServices returns the services loaded on this controller
	// with their name, the service controller's Version() and Super, sorted
	// by name, the framework's own excluded: every one for a super service,
	// the calling service alone for any other.
	ListAvailableServices() ([]*AvailableService, error)

	// GetServiceCatalog returns the catalog of a loaded service, "asn"
	// included; nil when the service declares none. serviceName empty or
	// the caller's own name returns the caller's catalog with items and
	// default rules by source; another catalog names them in full
	// (<service>.<source>).
	//
	// Errors: shared.service.not_found.
	GetServiceCatalog(serviceName string) (*ServiceCatalog, error)

	// -------------------------------------------------------------------------
	// Metrics Of Any Provider
	// A provider is a loaded service or MetricsProviderASN. At a network
	// target any service reads any network; at a node target a service reads
	// the nodes it is on, a super service any node. The provider's template
	// and data are validated as for ASN Web; each provider call is bounded to
	// 3 s.
	//
	// Errors: shared.service.not_found; asn.network.not_found;
	// asn.node.not_found; asn.service.not_super (a node the caller is not
	// on); shared.request.param_invalid (not exactly one of the target's
	// IDs, a window the template does not serve);
	// asn.service.metrics_invalid; asn.service.metrics_unavailable.
	// -------------------------------------------------------------------------

	// GetServiceMetricsTemplate returns a provider's template for target.
	GetServiceMetricsTemplate(provider string, target MetricsTarget) (*MetricsTemplate, error)

	// GetServiceMetrics returns a provider's data for target and window
	// (empty: the template's default), checked against its template.
	// MetricsProviderASN's data for a service that is not super covers its
	// own view: the nodes it is on, and the incidents ListIncidents reads
	// with Services ["", "asn"] and NodeIDs those nodes; for a super service
	// every node and namespace.
	GetServiceMetrics(provider string, target MetricsTarget, window string) (map[string]any, error)

	// -------------------------------------------------------------------------
	// Service Lifecycle Management
	// -------------------------------------------------------------------------

	// StartService triggers Start(config) on the service running on each matched node.
	// serviceScope and serviceScopeList determine the target set; see ServiceScope constants.
	StartService(serviceName string, serviceScope commonapi.ServiceScope, serviceScopeList []string) error

	// StopService triggers Stop() on the service running on each matched node.
	StopService(serviceName string, serviceScope commonapi.ServiceScope, serviceScopeList []string) error

	// ResetService triggers Stop() followed by Start() on each matched node.
	ResetService(serviceName string, serviceScope commonapi.ServiceScope, serviceScopeList []string) error

	// -------------------------------------------------------------------------
	// Ops Dispatch
	// -------------------------------------------------------------------------

	// SendServiceOps dispatches an op command to all nodes matched by serviceScope / serviceScopeList.
	// Fan-out, asynchronous.
	//
	// If paramErr != nil, the scope or scopeList is invalid; resChan is nil.
	// Otherwise, returns immediately; responses stream into resChan as nodes reply.
	// resChan is closed after all nodes have responded or timed out.
	// Check OpsResponse.FrameworkError before using ServiceResponse / ServiceError.
	//
	//	resChan, paramErr := ctrl.SendServiceOps(scope, list, cmd, params)
	//	if paramErr != nil { ... }
	//	for res := range resChan {
	//	    if res.FrameworkError != nil { ... }
	//	}
	SendServiceOps(
		serviceName string, serviceScope commonapi.ServiceScope, serviceScopeList []string,
		opCmd, opParams string,
	) (resChan <-chan *OpsResponse, paramErr error)

	// SendServiceOpsToNode dispatches an operation to a single node and blocks until it responds or times out.
	// If paramErr != nil, nodeID is invalid; res is nil.
	// Check res.FrameworkError before using res.ServiceResponse / res.ServiceError.
	SendServiceOpsToNode(serviceName, nodeID string, opCmd, opParams string) (res *OpsResponse, paramErr error)

	// -------------------------------------------------------------------------
	// Config Ops Dispatch
	// Scope is limited to ServiceScopeNodeGroup (3) or ServiceScopeNode (4).
	// -------------------------------------------------------------------------

	// AddConfigOps persists new config ops for the given scope, then fans out to all affected nodes.
	// If paramErr != nil, scope or scopeID is invalid; resChan is nil.
	// Otherwise, returns immediately; each OpsResponse reflects the result of ASNService.AddConfigOps on that node.
	// resChan is closed after all nodes have responded or timed out.
	AddConfigOps(serviceName string, serviceScope commonapi.ServiceScope, scopeID string, configParams []string) (resChan <-chan *OpsResponse, paramErr error)

	// UpdateConfigOp updates a single config op identified by configOpID, persists the change,
	// and fans out to affected nodes.
	// If paramErr != nil, scope or scopeID is invalid; resChan is nil.
	UpdateConfigOp(serviceName string, serviceScope commonapi.ServiceScope, scopeID, configOpID, configParam string) (resChan <-chan *OpsResponse, paramErr error)

	// DeleteConfigOps removes config ops by ID for the given scope, persists, and fans out to affected nodes.
	// If paramErr != nil, scope or scopeID is invalid; resChan is nil.
	DeleteConfigOps(serviceName string, serviceScope commonapi.ServiceScope, scopeID string, configOpIDs []string) (resChan <-chan *OpsResponse, paramErr error)

	// ListConfigOps returns config ops directly attached to the given scope.
	// Does not traverse the group-to-node inheritance hierarchy.
	// Synchronous; does not fan out to nodes.
	ListConfigOps(serviceName string, serviceScope commonapi.ServiceScope, scopeID string) ([]ConfigOp, error)

	// -------------------------------------------------------------------------
	// Node Topology
	// -------------------------------------------------------------------------

	// GetNetworks returns the full network tree. Each Network embeds nested Networks (subnetworks).
	GetNetworks() ([]*Network, error)

	// ListNetworks returns the networks matching filter, a page at a time, and
	// the number of matches. The returned networks carry no nested Networks;
	// use ParentID and filter.ParentID to walk the tree.
	ListNetworks(filter NetworkFilter, page iam.Page) (networks []*Network, total int, err error)

	// GetNodeByID returns full node details: hardware info, service-defined Metadata,
	// and ServiceInfo (service state, config source, active config ops).
	GetNodeByID(nodeID string) (*Node, error)

	// GetNodesByIDs returns the nodes of ids, as GetNodeByID returns them
	// and in the order given; an ID of no node the caller reads is skipped.
	// At most GetNodesByIDsMax IDs.
	//
	// Errors: shared.request.param_invalid (errMeta.field ids) for more.
	GetNodesByIDs(ids []string) ([]*Node, error)

	// UpdateNodeMetadata persists an opaque service-defined string on the node.
	// Retrievable via GetNodeByID().Metadata.
	UpdateNodeMetadata(nodeID, metadata string) error

	// SetConfigOfNode persists the service config (YAML, UTF-8) for the node.
	// Used on the next StartService() call targeting this node.
	SetConfigOfNode(serviceName, nodeID, config string) error

	// GetNodesOfNetwork returns the nodes of networkID, and of every network
	// below it when includeSubnetwork is true. If withService is true, only
	// nodes eligible for this service (this service in their service_names)
	// are returned, whether or not it is loaded yet; withService does not
	// filter links. Links are those with at least one endpoint in the covered
	// networks, oriented so From is in them: internal when To is too, external
	// otherwise. With withService true an endpoint may be a node that is not
	// in nodes.
	//
	// Errors: asn.network.not_found; shared.system.internal when a node's
	// lock is not acquired within lock.waiting_time (nodes are never skipped).
	GetNodesOfNetwork(networkID string, withService, includeSubnetwork bool) (nodes []*Node, links []*Link, err error)

	// MoveNodeToNetwork moves a node into targetNetworkID, under any root
	// network. Allowed when the calling service is on the node. The node keeps
	// its services, session, and tasks; its network scope follows the new
	// parent at once.
	//
	// Errors: asn.node.not_found; asn.network.not_found
	// (the target); AuthPermissionDenied (the calling service is not on the
	// node); ResourceAlreadyExists (the node's name is taken in the target
	// root network tree; rename and retry); RequestNotSupported (the node has
	// links, which never cross root networks, or a node group of any service
	// holds the node and the target is outside the subtree of that group's
	// network).
	MoveNodeToNetwork(nodeID, targetNetworkID string) error

	// SubscribeNodeStateChanges returns a channel for node changes.
	// One-shot: a second call returns an error.
	// On subscription, the channel first delivers a ChangeKindState change for
	// every node of this service (initial snapshot), then delivers incremental
	// changes of every kind. The channel is never closed during normal
	// framework operation.
	//
	// A consumer must branch on NodeStateChange.Kind and ignore kinds it does
	// not know: the fields a kind does not list are zero.
	//
	// Delivery is best effort: a change that finds the channel full is dropped
	// (and counted by the framework). Reconcile against GetNodeByID,
	// GetNodesOfNetwork, and ListNetworks at start and periodically. The task
	// slots in ServiceInfo and Node.AutoUpgrade are not in the initial
	// snapshot; read them with GetNodesOfNetwork or GetNodeByID when
	// subscribing.
	//
	// Changes describe the record, not the host: a node deleted, or a service
	// removed from it, may still have its packages on the host. A node task
	// that restarts asnsn changes the calling service's task slots
	// (ChangeKindNodeTask); a change of the auto-upgrade switch is
	// ChangeKindNodeAutoUpgrade. Credential changes inside the framework (token
	// issue, certificate binding or revocation) are not service-visible and
	// produce no change.
	SubscribeNodeStateChanges() (<-chan *NodeStateChange, error)

	// -------------------------------------------------------------------------
	// Root Networks And Their Admin Group
	// A service may create root networks (for example one per tenant). Each
	// root network has exactly one admin group: the controller creates it with
	// the root and deletes it with the root, and it grants view and manage on
	// the root and nothing else. Manage on a root itself comes only from its
	// admin group, so the group's members are the root's complete list of
	// administrators. Any service may change the members of any root's admin
	// group; the group is shared by every service and by ASN operators, so a
	// service adds and removes members one change at a time and never
	// replaces the list with one it keeps. ASN does not know what the service
	// uses a root for. Every method below acts on any root network, the
	// default root included, except that a service can neither delete nor
	// rename the default root (AuthPermissionDenied); an unknown network is
	// refused with asn.network.not_found and a network that is not a root
	// with RequestParamInvalid. The service decides beforehand whether its
	// own user may act. Audited as service:<name>.
	//
	// The default root (Network.DefaultRoot) is the root whose name the
	// controller configuration names. A root created with that name while no
	// root is marked becomes the default root at once (a root renamed to it,
	// at the controller's next start), and from then on no service can delete
	// or rename it, its creator included. Check Network.DefaultRoot
	// (ListNetworks) after creating a root whose name could be the configured
	// one, and again after a controller restart or after a root is deleted;
	// hand a root you cannot use as a tenant to an ASN operator.
	// -------------------------------------------------------------------------

	// CreateRootNetwork creates a root network. Root network names are unique
	// among all root networks (exact match); normalizing names and resolving
	// collisions is the service's job. A root given the configured default-root
	// name may become the default root (see above).
	//
	// The service keeps its own mapping from its tenant to the root network
	// ID. To survive a crash between this call and recording the ID, record
	// the intended name first, use a name that carries the service's own
	// tenant identifier (for example "<service>-<tenantID>"), and on
	// ResourceAlreadyExists during a retry adopt the root of that name
	// (ListNetworks with RootOnly).
	//
	// The root's admin group is created with it, empty; if the group cannot
	// be created, the root is not created either.
	//
	// Errors: ResourceAlreadyExists.
	CreateRootNetwork(name, description string) (networkID string, err error)

	// RenameRootNetwork renames a root network other than the default root.
	// Same uniqueness rule as CreateRootNetwork.
	//
	// Errors: asn.network.not_found; RequestParamInvalid (not a
	// root); AuthPermissionDenied (the default root); ResourceAlreadyExists.
	RenameRootNetwork(networkID, newName string) error

	// DeleteRootNetwork deletes a root network with the whole subtree: every
	// network and every node in it, of every service, their links and node
	// groups, and the root's admin group; other network-type groups lose the
	// deleted networks, and one left with none is deleted. Each node is told
	// to unregister; every service on a deleted node receives
	// ChangeKindNodeDeleted, and every service receives
	// ChangeKindRootNetworkDeleted. Confirm with the user
	// before calling it, listing the nodes of other services
	// (GetNodesOfNetwork with withService false and includeSubnetwork true,
	// which covers the whole subtree). The default root
	// (Network.DefaultRoot) cannot be deleted by a service.
	//
	// Hosts are not cleaned up: asnsn, the service debs, and the node
	// credential stay on each host, as for every node deletion, and the
	// host is cleaned up by hand.
	//
	// Errors: asn.network.not_found; RequestParamInvalid (not a
	// root); AuthPermissionDenied (the default root).
	DeleteRootNetwork(networkID string) error

	// RootAdminGroupAddMembers adds accounts to the root network's admin
	// group. Only accounts already in the calling service's IAM namespace are
	// accepted (created by the service, signed up through it, or joined by
	// being a member of any network-type group). Each account also joins
	// every service configured on the controller that has an IAM namespace,
	// and stays in them after it leaves the group. Members administer the
	// networks and nodes under the root in ASN as well, including IPMI and
	// node tasks that restart every service on a node; the root itself is
	// changed only by an ASN operator.
	//
	// Errors: asn.network.not_found; RequestParamInvalid (not a root, or a
	// malformed account ID); AuthPermissionDenied (accounts outside the
	// calling service's namespace, named in the error); GroupNotFound (the
	// controller lost the root's admin group, which is a controller defect).
	RootAdminGroupAddMembers(networkID string, accountIDs []string) error

	// RootAdminGroupRemoveMembers removes accounts from the root network's
	// admin group, whoever added them. The accounts stay in the services they
	// joined.
	//
	// Errors: as RootAdminGroupAddMembers, without AuthPermissionDenied.
	RootAdminGroupRemoveMembers(networkID string, accountIDs []string) error

	// RootAdminGroupListMembers lists the members of the root network's admin
	// group, a page at a time, and the number of members. A member outside
	// the calling service's namespace is listed from its ASN record, so a
	// page always matches total.
	//
	// Errors: asn.network.not_found; RequestParamInvalid (not a root);
	// GroupNotFound (as RootAdminGroupAddMembers).
	RootAdminGroupListMembers(networkID string, page iam.Page) (accounts []*iam.Account, total int, err error)

	// -------------------------------------------------------------------------
	// Node Group Management
	// All methods are re-entrant.
	// -------------------------------------------------------------------------

	// CreateNodeGroup creates a node group scoped to this service within the given network.
	CreateNodeGroup(serviceName, networkID, name, description, metadata string) error

	// ListNodeGroups returns all node groups for this service in the given network.
	ListNodeGroups(serviceName, networkID string) ([]*NodeGroup, error)

	// GetNodeGroupByID returns group details including service-defined Metadata and active ConfigOps.
	GetNodeGroupByID(serviceName, nodeGroupID string) (*NodeGroup, error)

	// UpdateNodeGroupMetadata persists service-defined metadata on the group.
	UpdateNodeGroupMetadata(serviceName, nodeGroupID, metadata string) error

	// DeleteNodeGroup removes the node group. Member nodes are not affected.
	DeleteNodeGroup(serviceName, nodeGroupID string) error

	// SetConfigOfNodeGroup persists service config for the group.
	// Member nodes inherit this config unless they have a node-level config override.
	SetConfigOfNodeGroup(serviceName, nodeGroupID, config string) error

	// AddNodesToNodeGroup adds the specified nodes to the group. A group holds
	// only nodes of its network and that network's subnetworks.
	//
	// Errors: RequestParamInvalid (a node lies outside the subtree of the
	// group's network; meta id lists those nodes).
	AddNodesToNodeGroup(serviceName, nodeGroupID string, nodeIDs []string) error

	// RemoveNodesFromNodeGroup removes the specified nodes from the group.
	RemoveNodesFromNodeGroup(serviceName, nodeGroupID string, nodeIDs []string) error

	// -------------------------------------------------------------------------
	// Node Enrollment And Node Tasks
	// CreateNode, JoinNode, GetInstallToken and DeleteNode each perform their
	// whole controller-side effect at call time (the node is created, the
	// service is added, the service is removed, the node is destroyed).
	// CreateNode, JoinNode, UpgradeNode and DeleteNode answer the host-side
	// work still to be done with one HostResult: nothing, a node task the
	// framework runs on the host itself, or a ScriptToken for a host that
	// cannot run node tasks. Which of task and script is decided only by
	// whether the node registered the task capability (Node.TaskCapable); a
	// queued or failed task never turns into a token.
	// RedeemScriptToken turns any ScriptToken, whatever call issued it, into
	// the script bytes; it makes no service-visible change.
	//
	// A node task that changes packages restarts asnsn, and so every service
	// on the node, which sees the node go offline and come back. On a node in
	// Maintenance, or in Maintenance when the task runs, the other services
	// on the node stay stopped until the node leaves Maintenance. A queued task
	// is sent when the node can take it.
	//
	// Task status: JoinNode and UpgradeNode return a HostTask.RequestID, which
	// the calling service follows through ServiceInfo.PendingTask (queued),
	// RunningTask (sent) and LastRequest (ended); the request is over when
	// LastRequest.RequestID equals it. Status is OK or Failed only; the cause
	// is for an ASN operator. Another actor's task that restarts the node
	// shows in RunningTask and LastTask without a RequestID, as Kind upgrade or
	// install when it changed the calling service's deb and Kind restart
	// otherwise; it names no actor, service, or package. A Failed task without
	// a RequestID on a node in Maintenance leaves the calling service stopped
	// until an ASN operator acts; there is no call of the service's to repeat.
	// Whether the service then loads at the new version shows, as before, in
	// ServiceInfo.Version and State.
	//
	// Typical flow: the service issues a token and hands it to the operator or
	// the device; the device presents it back to the service, which redeems it
	// with RedeemScriptToken and serves the returned script bytes itself.
	//
	// These methods act only for the calling service: none takes a service name,
	// and every script covers asnsn plus the calling service's deb only. The
	// one exception is SetNodeAutoUpgrade, a node setting whose upgrades move
	// every service on the node. Install
	// specs (deb coordinates, apt repos, asnsn versions) come from the
	// controller's asn.conf.
	//
	// Node credentials are framework-internal. Key minting, certificate signing,
	// binding and revocation happen inside the framework as a side effect of
	// these calls and of the scripts running on the host; the service never sees
	// a key or certificate, cannot bind or unbind one, and cannot query a node's
	// credential state.
	//
	// A node whose host can no longer authenticate (the machine was replaced, its
	// key was lost, or its certificate expired) cannot be recovered with an
	// install token: an install script never replaces the credential of a node
	// that already has one. Recovery is one of:
	//   - an operator unbinds the node's certificate from ASN web, after which a
	//     fresh install token re-enrolls it under the same node ID;
	//   - when the calling service is the node's last, DeleteNode (which revokes
	//     the credential) followed by JoinNode with DeleteEmptyNode false (the
	//     node keeps its ID), or by CreateNode with DeleteEmptyNode true (a new
	//     node). On the same host, run the uninstall script first so the old
	//     certificate is removed.
	// A service can never do this for a node other services are still on: only
	// ASN may revoke the credential of a node shared with other services.
	// -------------------------------------------------------------------------

	// CreateNode creates a framework-owned node for the calling service and
	// returns an install token for it.
	//
	// The node is placed under ParentNetworkID (its network path derives from
	// that placement) with service_names set to the calling service. NodeName
	// must be unique across the whole root network tree that the parent belongs
	// to, not only within the parent: a name already there fails the call and
	// nothing changes (JoinNode adds the service to a node that exists).
	//
	// The host half is always HostActionScript: a new node has not
	// registered, so it has no task capability. Running the install script
	// (ScriptKindInstall) installs asnsn and the deb; asnsn registers and
	// loads the service.
	CreateNode(req CreateNodeRequest) (*CreateNodeResult, error)

	// JoinNode adds the calling service to the node nodeID, which exists:
	// one with other services on it, or one kept serviceless by DeleteNode
	// (DeleteEmptyNode false). A node the service is already on is a no-op
	// that answers as below. tokenTTLSeconds is the token's lifetime; see
	// ScriptToken.ExpiresAt.
	//
	// The host half (CreateNodeResult.Host, Created false):
	//   - HostActionTask on a node that runs node tasks: an install task for
	//     the calling service's deb, sent or queued, with a RequestID to
	//     follow. The service is recorded without loading it; the asnsn the
	//     task restarts loads it. The task restarts every service on the
	//     node; on a node with auto-upgrade on that is behind the controller,
	//     an automatic upgrade and a second restart follow. A call while the
	//     service's install is queued returns that install;
	//   - HostActionNone when the deb is already at the version the
	//     controller serves, or the call withdrew this service's queued
	//     uninstall; the service is loaded at once;
	//   - HostActionScript on any other node: an install token
	//     (ScriptKindInstall). An online node is told to load the .so and
	//     Init() the service at once, which succeeds only if the deb is
	//     already on the host; an offline node loads it at its next
	//     registration. Running the install script puts the deb in place,
	//     after which asnsn restarts, re-registers and loads the service.
	//
	// Errors: asn.node.not_found.
	JoinNode(nodeID string, tokenTTLSeconds int64) (*CreateNodeResult, error)

	// GetInstallToken returns a fresh install token for an EXISTING node the
	// calling service is already on (in its service_names). Use it to (re)install
	// or upgrade asnsn and the calling service's deb on the node's host: after the
	// deb version in asn.conf is bumped, after a host was reimaged, or when the
	// token returned by CreateNode has expired.
	//
	// It changes nothing on the node itself; its only effect is issuing the
	// token. Tokens issued earlier stay valid until they expire. A node the
	// calling service is not on is refused; use JoinNode to join one. It is
	// the explicit request for a script on a node whose asnsn cannot take
	// tasks (broken, reimaged): UpgradeNode on such a node queues a task.
	// tokenTTLSeconds is the token's lifetime; see ScriptToken.ExpiresAt.
	GetInstallToken(nodeID string, tokenTTLSeconds int64) (*ScriptToken, error)

	// DeleteNode removes the calling service from the node and starts the
	// host cleanup. Access-sensitive; audited.
	//
	// All controller-side removal happens here, not at redemption:
	//   - The calling service is torn down (Stop() + Finish() + unload of the .so
	//     on an online node) and dropped from service_names.
	//   - If other services remain on the node, nothing else changes; one service
	//     can never tear down a node another service still uses.
	//   - If the calling service was the node's last, the node's credential is
	//     revoked (a live node loses its session). DeleteEmptyNode then decides
	//     the node record: true destroys it (node-group membership and node
	//     config included); false keeps it, serviceless, and it comes back only
	//     through JoinNode.
	//
	// The host half (DeleteNodeResult.Host):
	//   - HostActionTask when other services remain on a node that runs node
	//     tasks: an uninstall task, sent or queued, purges the calling
	//     service's deb; the HostTask has no RequestID. The service's queued
	//     upgrade on the node, if any, is dropped. The task restarts every
	//     service on the node; on a node in Maintenance the other services
	//     stay stopped until it leaves Maintenance. The removal
	//     is fire-and-forget for the calling service: it is off the node when
	//     the call returns and sees neither the task nor its outcome; an ASN
	//     operator sees and retries a failed purge;
	//   - HostActionScript otherwise (the calling service was the node's
	//     last, or the node cannot run node tasks): an uninstall token
	//     (ScriptKindUninstall). It stays redeemable even when the node was
	//     destroyed. The service may discard it if the host does not need
	//     cleaning up; the removal above has already taken effect either way.
	//
	// Install tokens the calling service issued for the node earlier no longer
	// redeem, since the service is no longer on the node.
	DeleteNode(req DeleteNodeRequest) (*DeleteNodeResult, error)

	// UpgradeNode moves asnsn and the calling service's deb on the node to
	// the versions this controller serves, from the configured APT sources:
	// up, or down when the node runs a newer version.
	// The node restarts asnsn, which restarts every service on it, and
	// registers again on the new versions. A node below the controller's
	// version window leaves Maintenance on success. tokenTTLSeconds is the
	// lifetime of a returned token; see ScriptToken.ExpiresAt.
	// ServiceInfo.UpgradeAvailable tells beforehand whether the answer would
	// be other than HostActionNone.
	//
	// Checked in this order; the first that applies answers:
	//   - AuthPermissionDenied: the calling service is not on the node;
	//   - asn.node.task_unsupported: the node is above the controller's
	//     version window (an install script cannot help either);
	//   - asn.node.upgrade_blocked: other services on the node must move to a
	//     new line with it; an ASN operator upgrades the whole node;
	//   - HostActionNone: the node last registered the versions the
	//     controller serves for asnsn and the calling service's deb;
	//   - HostActionScript: the node does not run node tasks; an install
	//     token (ScriptKindInstall), which installs or moves the packages to
	//     the served versions;
	//   - HostActionTask, queued with PendingReasonOffline: the node is not
	//     connected; the upgrade is sent when it registers;
	//   - HostActionTask, queued with PendingReasonBusy: a node task is in
	//     flight, or the controller's task limit is reached;
	//   - HostActionTask, sent, with TaskID.
	//
	// A queued upgrade is the calling service's own entry: it never replaces
	// and is never replaced by its queued install, and is sent after that
	// install ended and the node registered again. A call while it is queued
	// returns it. Before it is sent it is checked again: with nothing to
	// change it ends OK without a TaskID, refused it ends Failed without a
	// TaskID, in LastRequest. It has no withdraw call; DeleteNode drops it.
	UpgradeNode(nodeID string, tokenTTLSeconds int64) (*HostResult, error)

	// SetNodeAutoUpgrade turns automatic upgrade of the node on or off. With it
	// on, whenever the node is inside the controller's version window or below
	// it (whatever its line; never above it) and asnsn or any service deb on
	// it is at another version than this controller serves, older or newer,
	// the controller moves the whole node to the served versions: asnsn
	// restarts, and so does every service on the node, including other
	// services'. Upgrades start as soon as the controller restarts with other
	// builds, a few nodes at a time, and also right after an install on a node
	// off the served versions (a second restart). One attempt is made
	// per target version set; after a failure the node is held
	// (Node.AutoUpgradeHeld) until the target changes or the switch is turned
	// off and on again. Setting the value the node already has changes nothing.
	// Only nodes inside the controller's version window are upgraded
	// automatically; a node in Maintenance never is.
	//
	// The setting belongs to the node, not to the calling service: an ASN
	// operator and every service on the node can change it, and every service
	// on the node is told (ChangeKindNodeAutoUpgrade). The upgrade shows in
	// ServiceInfo as another actor's upgrade, without RequestID, also for the
	// service that turned the switch on.
	//
	// Refused:
	//   - AuthPermissionDenied: the calling service is not on the node;
	//   - asn.node.task_unsupported: turning it on for a node that cannot run
	//     node tasks.
	SetNodeAutoUpgrade(nodeID string, enabled bool) error

	// RedeemScriptToken renders the script a token stands for. It is the single
	// redemption point for every token, whichever call issued it; the script's
	// kind follows the token's Kind. token is ScriptToken.Token as presented by
	// the host; it must have been issued to the calling service and must not be
	// expired.
	//
	// Redemption makes no service-visible change: it never creates, modifies or
	// deletes a node, never changes its service_names, state or config, and never
	// consumes the token, so it may be repeated any number of times until the
	// token expires. Redeeming an install token does record framework-internal
	// credential state (each rendered script carries a freshly signed candidate
	// certificate), and the number of unregistered candidates per node is
	// capped: past the cap redemption fails with ResourceLimitReached until one
	// registers or the candidates expire.
	//
	// An install script (ScriptKindInstall) installs or upgrades asnsn and the
	// calling service's deb at the versions in asn.conf, and carries the
	// credential the node needs to register. The calling service must still be
	// on the node at redemption time. Before changing anything, the script
	// checks the host and aborts if the host already belongs to a different node,
	// or if any package is installed at a version higher than the target. A host
	// already enrolled as this node keeps its own credential, so re-running an
	// install script on a working node never disrupts it.
	//
	// An uninstall script (ScriptKindUninstall) purges the calling service's
	// deb and restarts asnsn; when the service was the node's last, it also
	// purges asnsn and removes the node's credential and asn.conf. Which of the
	// two was fixed when DeleteNode ran. Before changing anything, the script
	// checks that the host belongs to this node and aborts otherwise.
	//
	// Both scripts are idempotent and safe to re-run.
	RedeemScriptToken(token string) (*Script, error)
}
