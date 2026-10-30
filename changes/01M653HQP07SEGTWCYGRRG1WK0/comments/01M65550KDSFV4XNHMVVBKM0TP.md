---
author: keenan
created: 2026-10-30T01:00:25Z
reply_to: ""
---
Fixed the search-result layout: the shared button rule was centring each row at its max-content width, so titles and authors could drift off the sidebar. Search rows now stretch to the sidebar's width and use normal weight, matching the linked-issue rows. CI is green at 451332d.
