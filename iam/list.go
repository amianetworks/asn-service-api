// Copyright 2026 Amiasys Corporation and/or its affiliates. All rights reserved.

package iam

// Page selects a window of a sorted list result: the rows from Offset on,
// at most Limit of them. Every list method takes it with one rule:
//
//   - Offset is a row count, any value >= 0.
//   - Limit 0 is no limit; a positive Limit returns at most that many rows.
//   - The total a list returns is the number of matches before paging.
//
// Lists are of two classes. A configuration list (accounts, groups,
// networks, rules, contact groups) does not grow with traffic and has no
// cap: the zero Page selects everything. A record list (audit records,
// structured logs, log lines, incidents, deliveries) grows with time: it
// requires Limit 1–500, and may cap how deep a page reaches and the total
// it counts (a capped total reads "that many or more"). A record list's
// method says that it is one and names its caps.
type Page struct {
	Offset int
	Limit  int
}

// PageLimitMax is the largest Limit a record list takes.
const PageLimitMax = 500

// AccountListFilter restricts AccountList. Conditions are ANDed across fields; the
// values within one list are ORed. Zero values do not filter. At most 1000 values
// per list, none of them empty.
type AccountListFilter struct {
	IDs         []string // unknown or malformed IDs are ignored
	ExcludeIDs  []string // unknown or malformed IDs are ignored
	GroupFilter AccountGroupFilter
	// Keyword is a case-insensitive substring of the username, email, phone number,
	// or the WeChat nickname, Google name, Google email or Apple email bound under
	// the service.
	Keyword    string
	MfaEnabled *bool // nil = no filter
}

// AccountGroupFilter restricts AccountList by group membership, as an AND of
// ORs: an account matches when, for every inner list of Groups, it is a
// member of at least one group in that list, and it is a member of no group
// in ExcludeGroups. An empty Groups does not filter; an empty inner list is
// refused (shared.request.param_invalid). At most GroupFilterNamesMax group
// names in the whole filter, inner lists and ExcludeGroups together.
//
// GroupServiceAdmin may appear in any inner list or in ExcludeGroups: it is
// the calling service's admin group, which lives in ASN's namespace.
//
// Admins who are also in "ops" or "noc":
//
//	AccountGroupFilter{Groups: [][]string{{iam.GroupServiceAdmin}, {"ops", "noc"}}}
type AccountGroupFilter struct {
	Groups        [][]string // group names; member of one in each inner list
	ExcludeGroups []string   // group names; member of none
}

// GroupServiceAdmin names the calling service's admin group in an
// AccountGroupFilter. A service cannot create a group of this name.
const GroupServiceAdmin = "$service-admin"

// GroupFilterNamesMax bounds the group names of one AccountGroupFilter.
const GroupFilterNamesMax = 1000

// AccountSortField is what AccountList sorts by.
type AccountSortField int

const (
	AccountSortCreatedAt AccountSortField = iota
	AccountSortUsername
	AccountSortEmail
	AccountSortPhone // country code, then number
)

// AccountListSort orders AccountList. Ties are always broken by ID ascending. With
// AccountSortEmail and AccountSortPhone, accounts without one come last in either
// direction, by ID ascending.
type AccountListSort struct {
	Field AccountSortField
	Desc  bool
}

// GroupListFilter restricts GroupList. Conditions are ANDed across fields; the
// values within one list are ORed. Names are matched literally.
type GroupListFilter struct {
	Names    []string // exact names
	Prefixes []string // name starts with
	Suffixes []string // name ends with
	Members  []string // account IDs; group contains any
}

// GroupSortField is what GroupList sorts by.
type GroupSortField int

const (
	GroupSortCreatedAt GroupSortField = iota
	GroupSortName
)

// GroupListSort orders GroupList. Ties are always broken by ID ascending.
type GroupListSort struct {
	Field GroupSortField
	Desc  bool
}
