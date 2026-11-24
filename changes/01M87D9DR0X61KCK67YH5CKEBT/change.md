---
title: "Keep a model's turn on one axis, snap to named views, and link the two sides of a diff"
state: merged
author: keenan
base: main
head: 32eefb58a7206f46dfbc280b2d038894e4db865e
head_ref: model-viewer-rotation
closes:
  - 01M87CY5GP3CS51X8KGCX2W4V4
created: 2026-11-24T18:32:31Z
merged_base: 4489805d9d86920f41469f281c91a19acb904e58
merged_head: 32eefb58a7206f46dfbc280b2d038894e4db865e
merged_by: keenan
merged_at: 2026-11-24T19:35:39Z
---
Closes #369.

The viewer turned a model as a free trackball: each pointer move composed a
rotation about the screen's right and up axes, with nothing tracking the model's
own up. A hand-drawn drag is never straight, so every stroke added a little roll
nobody asked for, and after a couple of drags there was no gesture left that
spins the part in place. On a diff the two viewers were also independent, so the
same file before and after drifted to different angles and could not be compared.

## What changed

**One axis per gesture.** The first five pixels of a drag decide which axis the
reader is asking for, and the rest of the gesture stays on it. The travel spent
before the choice is applied rather than dropped, so the model still follows the
pointer. It is still a trackball — a vertical drag can still roll the part over
— but a mostly horizontal drag can no longer tilt it.

**Front, Top and Right.** Three buttons in their own row, low and to the left so
a narrow diff pane wraps one cluster rather than two. The camera stays put and
the model turns to meet it, so a view is the turn that maps the model's own axes
onto the camera's basis: front sets +z at the reader with +y up, top puts +y
there, right puts +x there. The target is built from the camera's basis when it
is asked for, so it holds at any zoom, and the turn eases to it with a slerp, or
arrives at once under `prefers-reduced-motion`. The row marks the view the model
is at and a drag clears it, so it never claims an angle the model has left.

**A linked diff pair.** Two viewers in one `.media-diff` are the same file
before and after, and both are scaled to the same unit sphere, so an orientation
means the same thing in each. They publish their turn to each other and start
linked. The Sync button unlinks them for a reader who wants each side at its own
angle; linking again hands the angle of the viewer that was clicked to its
sibling, so neither jumps on the next drag. A lone model gets no Sync button. A
disposed viewer leaves the pair, and a viewer that finishes loading second takes
the turn that is already there.

The mode buttons now carry `aria-pressed` beside the `active` class, so the
wireframe and the link announce their state instead of only showing it.

`Matrix4` and `Quaternion` are re-exported from the vendored bundle for the view
targets, regenerated with `scripts/vendor-three.py`. The viewer README and
`docs/media.md` say what the new buttons do.

## Verification

- A throwaway headless-Chromium harness, against the bundled three.js, with two
  STL models in a `.media-diff` and a third host outside one: a drag with 3px of
  vertical drift turns about the screen up axis only (right and out components
  under 1e-3), a diagonal drag stays on one axis, the sibling takes the same
  turn and stops taking it when unlinked, each view puts its own axis at the
  reader, reset returns to the import pose, and the lone model's toolbar has no
  Sync. Run with `prefers-reduced-motion` forced for the snap assertions, since
  virtual time does not drive the animation frames.
- `vole workflow run verify` passes (the whole job, including the docs build,
  links, licences and the race suite).
- `python3 scripts/vendor-three.py --check` reports the bundle up to date.

No JavaScript test runner is in this repository, so none of the above is
committed; a browser test would be new infrastructure rather than part of this
change.

## Not done

The other two ideas from the discussion are deliberately not here: making the
turntable the default (vertical drag is still free, not clamped) and easing a
turn back to level when it is released. Both are more opinionated about how a
model should sit, and both are easier to judge once the axis lock and the named
views are in use.
