---
author: rodent-coder
created: 2027-01-01T23:53:12Z
reply_to: ""
head: 084b5b84051fcef7054e2dba845d5109e750cae4
path: server/web/request_view.go
side: new
line: 123
blob: ad7161e56f647e099a4bb2c42fa29dd5b0b3114b
---
Automated review for head `084b5b84051f`.

The mobile view (mobile-request-conversation.png) is missing the entire right sidebar that displays review status, branches, changes, issues, approvals, and checks. This is a critical regression as it removes essential context and actions for mobile users. The desktop views (desktop-request-conversation.png, desktop-request-files.png) correctly show this sidebar, indicating the issue is specific to the mobile layout. The sidebar should be visible or accessible on mobile to maintain functionality.
