// Copyright 2027 Amiasys Corporation and/or its affiliates. All rights reserved.

package iam

import "time"

// Enterprise SSO: staff of a customer sign in with their company's identity
// provider (IdP). IAM runs the protocol and keeps every secret; the service
// owns its callback pages, its UI and what a connection means to it. Times are
// zero when unset.
//
// An IdP tenant is one organization inside one IdP, keyed by (Issuer, Tenant)
// and shared by every service. It holds the email domains proven to belong to
// it. A connection is the enablement of one IdP tenant in the calling service;
// a federated identity is the IdP's (Issuer, Subject) of one user, held by at
// most one account in every service.

// SsoProvider is the preset of a connection.
type SsoProvider string

const (
	SsoProviderEntra           SsoProvider = "entra"            // Microsoft Entra ID
	SsoProviderOIDC            SsoProvider = "oidc"             // any OIDC IdP signing ID tokens with RS256
	SsoProviderGoogleWorkspace SsoProvider = "google_workspace" // not available yet
)

// SsoCloud is the Entra cloud; empty for the other providers.
type SsoCloud string

const (
	SsoCloudGlobal SsoCloud = "global"
	SsoCloudChina  SsoCloud = "china"
)

// SsoApp is whose IdP app a connection signs in through: the customer's own
// (client ID and secret entered by hand) or the platform app of the service,
// which only setup flows create.
type SsoApp string

const (
	SsoAppOwn      SsoApp = "own"
	SsoAppPlatform SsoApp = "platform"
)

// SsoSubjectScope says whether the IdP gives one user the same subject in
// every app (tenant) or a different one per app (client, pairwise subjects).
type SsoSubjectScope string

const (
	SsoSubjectScopeTenant SsoSubjectScope = "tenant"
	SsoSubjectScopeClient SsoSubjectScope = "client"
)

type SsoClientAuth string

const (
	SsoClientAuthBasic SsoClientAuth = "client_secret_basic"
	SsoClientAuthPost  SsoClientAuth = "client_secret_post"
)

type SsoStatus string

const (
	SsoStatusDisabled SsoStatus = "disabled"
	SsoStatusEnabled  SsoStatus = "enabled" // requires a bound connection
)

// SsoSubjectChange is what a login does when the email's account holds an
// identity of the same tenant with another subject: the email now belongs to
// another directory user.
type SsoSubjectChange string

const (
	SsoSubjectChangeAllow SsoSubjectChange = "allow" // sign in and replace the identity
	SsoSubjectChangeDeny  SsoSubjectChange = "deny"  // refuse: shared.auth.permission_denied, meta cause=subject_changed
)

// SsoDomainStatus is the proof of a domain. A pending domain has no effect.
type SsoDomainStatus string

const (
	SsoDomainPending     SsoDomainStatus = "pending"
	SsoDomainIdPVerified SsoDomainStatus = "idp_verified"
	SsoDomainDNSVerified SsoDomainStatus = "dns_verified"
)

// SsoSetupPurpose is what a setup flow does.
type SsoSetupPurpose string

const (
	SsoSetupCreate  SsoSetupPurpose = "create"  // create a platform-app connection (entra)
	SsoSetupRefresh SsoSetupPurpose = "refresh" // re-consent through the platform app; adds the IdP's verified domains
	SsoSetupTest    SsoSetupPurpose = "test"    // a test sign-in through any connection; may bind it
)

// SsoDomain is an email domain of a connection's tenant. A TXT proof is pending
// until PendingExpireAt: the whole entry when Status is pending, a re-proof of a
// proven domain otherwise.
type SsoDomain struct {
	Name            string
	Status          SsoDomainStatus
	VerifiedAt      time.Time
	ProofPending    bool
	PendingExpireAt time.Time
}

// SsoLastError is the last failed IdP request of a connection, cleared by a
// successful exchange.
type SsoLastError struct {
	Code       string // the shared error code
	Step       string // discovery, jwks, token or graph
	OAuthError string // the provider's oauth error
	At         time.Time
}

// SsoConnection is the enablement of one IdP tenant in the calling service. Its
// client secret is never returned: ClientSecretSet says whether one is stored.
//
// A connection is inert until bound: until a sign-in proves control of its
// tenant (a setup flow). An unbound connection routes no domain, cannot be
// enabled and cannot manage domains, list or unbind identities, or release
// emails (shared.resource.state_invalid). A service has at most one bound
// connection per tenant.
type SsoConnection struct {
	ID       string
	TimeInfo TimeInfo

	// The tenant fields; immutable. Once bound, they equal the tenant's.
	Provider     SsoProvider
	Cloud        SsoCloud
	Tenant       string // the IdP's organization ID (Entra tid); empty for oidc
	Issuer       string
	SubjectClaim string
	SubjectScope SsoSubjectScope

	DisplayName     string
	App             SsoApp
	ClientID        string // own app only
	ClientSecretSet bool   // own app only
	ClientAuth      SsoClientAuth
	SecretExpiresAt time.Time // informational

	Bound bool
	// Status enabled routes every proven domain of the tenant to this
	// connection in the calling service.
	Status SsoStatus
	// Enforced only changes SsoLookup's answer: it blocks no other login method.
	Enforced bool
	// CreateAccounts lets a login create an account for an IdP user who has
	// none (with AuthFlowInit's createIfNotExist).
	CreateAccounts  bool
	OnSubjectChange SsoSubjectChange
	// EffectiveOnSubjectChange is the tenant's policy across services: deny
	// when any bound connection of the tenant, in any service, says deny.
	EffectiveOnSubjectChange SsoSubjectChange
	Metadata                 string // opaque to IAM, at most 64 KiB
	LastError                *SsoLastError
	Domains                  []SsoDomain // the tenant's, once bound
	LastLoginAt              time.Time   // best effort
}

// SsoConnectionCreate creates an unbound own-app connection (an oidc one, or
// an entra one with the customer's own app); bind it with a test setup. An
// empty field takes IAM's default; CreateAccounts nil means true.
type SsoConnectionCreate struct {
	Provider     SsoProvider
	Cloud        SsoCloud        // entra only
	Tenant       string          // entra only: the directory (tenant) ID
	Issuer       string          // oidc only: an absolute https URL naming one organization
	SubjectClaim string          // oidc only; default sub, never a mutable claim such as email
	SubjectScope SsoSubjectScope // oidc only, required

	DisplayName     string // 1..64 characters
	ClientID        string
	ClientSecret    string
	ClientAuth      SsoClientAuth // default client_secret_basic
	SecretExpiresAt time.Time

	Enforced        bool
	CreateAccounts  *bool
	OnSubjectChange SsoSubjectChange // default allow
	Metadata        string
}

// SsoConnectionUpdate changes the fields that are not nil. The tenant fields
// are immutable. An empty ClientSecret clears the stored one.
type SsoConnectionUpdate struct {
	DisplayName     *string
	ClientID        *string
	ClientSecret    *string
	ClientAuth      *SsoClientAuth
	SecretExpiresAt *time.Time

	Status          *SsoStatus
	Enforced        *bool
	CreateAccounts  *bool
	OnSubjectChange *SsoSubjectChange
	Metadata        *string
}

// SsoValidation is the outcome of SsoConnectionValidate: OK, or the failing
// step (discovery, issuer_mismatch, jwks) with its shared dependency code.
type SsoValidation struct {
	OK   bool
	Step string
	Code string
}

// SsoDomainProof is a domain and the DNS TXT record that proves it.
type SsoDomainProof struct {
	Domain   SsoDomain
	TXTName  string // _iam-sso.<domain>
	TXTValue string // iam-sso-verification=<token>
}

// SsoTenantRef names an IdP tenant.
type SsoTenantRef struct {
	Issuer string
	Tenant string
}

// SsoSetupInit starts a setup flow: ConnectionID for refresh and test;
// Provider, Cloud, DisplayName and Metadata for create. RedirectURI is one of
// the service's configured SSO redirect URIs.
type SsoSetupInit struct {
	Purpose      SsoSetupPurpose
	RedirectURI  string
	ConnectionID string
	Provider     SsoProvider
	Cloud        SsoCloud
	DisplayName  string
	Metadata     string
}

// SsoSetupCallback is one IdP callback of a setup flow, taken from the query of
// the redirect URI: {Code, State}, {Error, ErrorDescription, State}, or, for the
// consent return of an entra create or refresh, {AdminConsent, Tenant, State}.
// ClientSecret is for the test of an oidc connection only: it proves the signer
// holds the client (SsoTestResult.AdminVerified) and is never stored.
type SsoSetupCallback struct {
	State            string
	Code             string
	Error            string
	ErrorDescription string
	AdminConsent     string
	Tenant           string
	ClientSecret     string
}

// SsoSetupResult is what SsoConnectionSetupComplete returned: exactly one
// field is set.
type SsoSetupResult struct {
	Consent   *SsoConsentStep    // entra create or refresh, after the sign-in: nothing written yet
	Completed *SsoSetupCompleted // entra create or refresh, after consent
	Test      *SsoTestResult     // test
}

// SsoConsentStep is the entra create or refresh step that waits for the
// tenant's admin consent. Show the tenant, organization and domains to the
// signer and, on confirmation, send the browser to NextURL from the same tab.
type SsoConsentStep struct {
	Tenant          string
	Organization    string
	VerifiedDomains []string
	NextURL         string
}

type SsoRejectedDomainReason string

const (
	SsoRejectedBlocked         SsoRejectedDomainReason = "blocked"          // a public mail domain
	SsoRejectedProvenElsewhere SsoRejectedDomainReason = "proven_elsewhere" // proven for another tenant
	SsoRejectedOverCap         SsoRejectedDomainReason = "over_cap"         // past 100 domains
)

type SsoRejectedDomain struct {
	Domain string
	Reason SsoRejectedDomainReason
}

// SsoSetupCompleted is a completed create or refresh: the connection is bound,
// and a new one is disabled. Confirm the tenant, organization and domains with
// whoever started the setup before enabling or mapping it; delete a created
// connection they reject.
type SsoSetupCompleted struct {
	Connection      *SsoConnection
	Tenant          string
	Organization    string
	VerifiedDomains []string
	RejectedDomains []SsoRejectedDomain
}

// SsoTestOutcome is what a real sign-in by the tested IdP user would do.
type SsoTestOutcome string

const (
	SsoTestMatchSubject       SsoTestOutcome = "match_subject"        // the account holding the identity
	SsoTestLinkEmail          SsoTestOutcome = "link_email"           // links the identity to the email's account
	SsoTestSubjectChangeAllow SsoTestOutcome = "subject_change_allow" // replaces the email account's identity
	SsoTestSubjectChangeDeny  SsoTestOutcome = "subject_change_deny"  // refused
	SsoTestCreate             SsoTestOutcome = "create"               // creates an account
	SsoTestError              SsoTestOutcome = "error"                // fails with Error
)

// SsoTestResult is what a test sign-in found; it writes nothing but the
// binding. Error and BindingError hold IAM wire error envelopes.
//
// AdminVerified says the signer proved administrative control of the tenant
// (entra: an administrator role; oidc: the client secret given to the test).
// It approves nothing by itself: the service decides what to attach, on the
// signer's confirmation. Show Subject, Email and Outcome only to managers of
// the connection; to anyone else, only AdminVerified and the tenant.
type SsoTestResult struct {
	Issuer         string
	Tenant         string
	Subject        string
	Email          string
	EmailUsable    bool
	Outcome        SsoTestOutcome
	Error          string
	SubjectDiffers bool // a likely wrong SubjectScope (pairwise IdP declared tenant)

	Bound         bool
	BindingError  string
	BindingCause  string // e.g. not_admin
	AdminVerified bool
}

// SsoLookupResult says whether an email's domain has an enabled connection in
// the calling service. It depends only on the domain, never on whether an
// account with that email exists.
type SsoLookupResult struct {
	Available   bool
	Enforced    bool   // offer SSO first; other methods stay allowed
	DisplayName string // the connection's
}

// SsoCallback is the IdP's answer to an SSO login, taken from the query of the
// redirect URI and passed to AuthFlowVerify: {Code, State} or
// {Error, ErrorDescription, State}.
type SsoCallback struct {
	Code             string
	State            string
	Error            string
	ErrorDescription string
}

// SsoFederated is an SSO login's result for the service, returned by the
// AuthFlowVerify that completes an SSO credential whatever its state; the MFA
// steps do not repeat it. Keep it until the login reaches
// LoginFlowAuthenticated and act on it only then.
type SsoFederated struct {
	ConnectionID string
	Metadata     string // the connection's
	Issuer       string
	Tenant       string
	Subject      string
	Email        string // set only when usable: its domain is proven for the tenant
	Name         string
	// Linked: this login linked the identity to an existing account by its
	// email. An account whose email the service set without proof should not
	// be auto-joined to anything on it without a check.
	Linked bool
	// SubjectChanged: this login replaced the account's identity of the tenant
	// (the email changed hands at the IdP); consider ending the account's
	// other sessions.
	SubjectChanged bool
}

// FederatedIdentity is an IdP user held by an account. Account reads list only
// the identities whose tenant has a bound connection in the calling service.
type FederatedIdentity struct {
	Issuer      string
	Tenant      string
	Subject     string
	Audience    string // the client ID the ID token was issued to
	Email       string
	Name        string
	LinkedAt    time.Time
	LastLoginAt time.Time // the last SSO login in any service
}

// SsoIdentityRow is one account with its identities of a tenant.
type SsoIdentityRow struct {
	AccountID   string
	LastLoginAt time.Time // the newest of the identities'
	Identities  []FederatedIdentity
}
