---
title: "Lay out account details beside the profile bio"
state: closed
author: keenan
created: 2026-12-21T17:01:24Z
labels:
  - web
assignees:
  - keenan
---
On **Account → Profile**, Username, Status, Joined, and Instance role sit in one horizontal row of disabled inputs. The row is cramped and gives the fixed account facts the same visual weight as the bio editor, which is the only editable part of the page.

Give the profile tab a two-column layout: a narrow **Account details** card with the four read-only fields stacked vertically, and a wider **Profile bio** card holding the Markdown editor, a short description, a **View public profile** link, and the Save action. On narrower screens the cards stack; the details fields use two columns on tablets and one column on phones. Keep the fields disabled/readonly and restore the `#bio` anchor for the public profile's Edit bio link.
