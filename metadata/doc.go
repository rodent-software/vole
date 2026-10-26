// Package metadata implements the files Vole stores on refs/heads/vole.
//
// It is one package because the branch is one format: issues, comments, change
// requests, approvals and release artifacts are all frontmatter markdown, read
// and written by the same functions, and validated at the same push boundary.
//
// Layout:
//
//	refs/heads/vole
//	  issues/<ulid>/issue.md
//	  issues/<ulid>/comments/<ulid>.md
//	  requests/<ulid>/request.md
//	  requests/<ulid>/comments/<ulid>.md
//	  requests/<ulid>/approvals/<account-name>.md
//	  releases/<tag>/<artifact>
//
// Run records also live under runs/, but their format and queue belong to the CI
// subsystem; this package only reserves the path.
package metadata
