package web

// What a viewer may do in one repository, in the terms the pages use.
//
// Each function is one rule from forge/access, stated once. The tab that is
// shown, the button that is rendered, and the handler that would accept the write
// all ask the same question here, so a control cannot be offered to somebody the
// writer would refuse.
//
// The account name passed in is always the one a credential resolved to. Nothing
// here takes a name from a form field.

import "github.com/rodent-software/vole/forge/access"

// canDiscuss reports whether the account may take part in a repository at all:
// file an issue, comment on one, or open a change request. Those are one
// capability because discussing is what each of them is.
func canDiscuss(acl *access.ACL, name string) bool {
	return acl != nil && name != "" && acl.CanDiscuss(name)
}

// canOpenChangeRequest reports whether the account may open a change request. It
// is separate from canDiscuss because a repository can allow discussion while
// only trusting established contributors with requests.
func canOpenChangeRequest(acl *access.ACL, name string) bool {
	return acl != nil && name != "" && acl.CanOpenRequest(name)
}

// canMaintain reports whether the account holds the repository's maintainer
// capability: triaging other people's issues, approving change requests,
// allowing contributor CI, and managing releases. It says nothing about whose
// item is in front of it; that is canTriage's job.
func canMaintain(acl *access.ACL, name string) bool {
	return acl != nil && name != "" && acl.CanTriage(name)
}

// canTriage reports whether the account may manage one issue or change request:
// a maintainer may triage any of them, and its author may manage their own.
func canTriage(acl *access.ACL, name, author string) bool {
	return canMaintain(acl, name) || (author != "" && author == name)
}

// canApprove reports whether the account may approve change requests here. It
// does not decide whether one request may be approved: approving your own is a
// separate rule (see canApproveRequest), because the reader is owed the reason
// that applies rather than a general refusal.
func canApprove(acl *access.ACL, name string) bool {
	return canMaintain(acl, name)
}

// canApproveRequest is canApprove plus the self-approval rule. It is what the
// approve control is drawn from.
func canApproveRequest(acl *access.ACL, name, author string) bool {
	return canApprove(acl, name) && name != author
}

// canMerge reports whether the account may land a change request here. It is the
// approve capability: landing is the act of accepting the review, so the accounts
// that may approve may merge. The author is not excluded — merging your own request
// after somebody else approved it is the point of separating the two — and whether
// this approval count is satisfied is the gate's question, not this one.
func canMerge(acl *access.ACL, name string) bool {
	return canMaintain(acl, name)
}

// contributorOnly reports whether the account is a contributor and nothing more,
// so every branch it may push is inside its own contrib/ namespace. The rule
// matters to change requests: a contributor must open one from their own branch,
// because that is the only branch the pre-receive hook would have let them write.
func contributorOnly(acl *access.ACL, name string) bool {
	return acl != nil && name != "" && acl.RoleFor(name) == access.Contribute
}

// canAdminister reports whether the account holds the repository's admin role.
// An instance admin gets this on every repository through EffectiveRole, which is
// why the read path asks canRead rather than this.
func canAdminister(acl *access.ACL, name string) bool {
	return acl != nil && name != "" && acl.Can(name, access.Admin)
}

// canModerateComment reports whether the account may edit or delete a comment:
// the account that wrote it, or an admin repairing a thread.
func canModerateComment(acl *access.ACL, name, author string) bool {
	if acl == nil || name == "" {
		return false
	}
	return name == author || acl.RoleFor(name).AtLeast(access.Admin)
}
