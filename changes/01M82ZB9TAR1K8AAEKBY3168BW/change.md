---
title: "Turn the model freely instead of orbiting to a pole"
state: merged
author: keenan
base: main
head: 6064a74550d5c9d86c5b899010dc9a5cc7ba5622
head_ref: fix-free-rotation
created: 2026-11-23T01:11:54Z
merged_base: 0be968244db3882594fa65032ff6b4cf59385bb9
merged_head: 6064a74550d5c9d86c5b899010dc9a5cc7ba5622
merged_by: keenan
merged_at: 2026-11-23T01:31:09Z
---
Follow-up to #360, which landed at `0be9682`. This is the rotation fix only,
on top of `main`.

## What changes

A vertical drag could not roll the model over. `OrbitControls` clamps its polar
angle to `[0, π]`, so the model stopped at the pole after half a turn; horizontal
orbiting wrapped, but the far side of a pole was unreachable.

The pointer now turns the model itself, about the screen's own right and up
axes. Each move is a rotation applied to a group that holds the centred model, so
it can be rolled over and over in any direction, with no stop, and it turns about
its own middle rather than a corner. A drag the height of the canvas is still one
full turn, so the feel is the one the orbit had. A second pointer cancels the
turn and stays with OrbitControls, which keeps the wheel and pinch zoom, the pan,
and the distance limits the zoom buttons share.

Reset puts the turn back to identity. It also recomputes the spin group's world
matrix before measuring the model: the bounding box is measured in world space,
so a reset after a turn would otherwise measure the model at the angle it was
left at and place it off centre. That showed up in testing as a reset view that
was the right orientation but shifted a third of the canvas to the right.

## Verification

Headless Chromium against the bundled three.js, with an asymmetric tetrahedron:

- five vertical drags of 150 px each: the frame changed every time, where the
  orbit version changed it once and then stopped (`[true,false,false,false,false]`
  against `[true,true,true,true,true]`);
- three horizontal drags: still turning;
- reset, zoom in, and wireframe each still work, and reset returns the exact
  frame it started from (the world-matrix fix above);
- the model stays centred through repeated turns.

`gofmt`, `go vet ./...` and `go build ./...` are unaffected; `vole workflow
check` passes. The live instance already runs this head (`0.2.0+fix.6064a74`),
installed by the usual binary swap with `/root/vole-main-bd9ebad` kept for
rollback.
