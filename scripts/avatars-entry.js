/*! Vole avatars: DiceBear core 9.3.1 + Shapes 9.4.2, bundled into one script.
 *  MIT (code) and CC0 1.0 (Shapes design). See server/web/static/dicebear.LICENSE
 *  and server/web/static/dicebear-shapes.LICENSE.
 *
 *  Built with esbuild. To rebuild after changing the palette or the versions:
 *
 *    mkdir -p /tmp/dicebear && cd /tmp/dicebear && npm init -y
 *    npm i @dicebear/core@9.3.1 @dicebear/shapes@9.4.2 esbuild@0.25.9
 *    npx esbuild /path/to/scripts/avatars-entry.js \
 *      --bundle --minify --format=iife \
 *      --outfile=/path/to/server/web/static/dicebear-avatars.min.js
 *
 *  Then run `vole workflow run verify` so the licence inventory is checked. */
import { createAvatar } from "@dicebear/core";
import * as shapes from "@dicebear/shapes";

// The ground comes from the element, not from this file: vole.css owns the seven
// Everforest grounds, and reading the computed colour keeps the initial the
// server renders and the finished mark on the same ground.
const ground = (el) => {
  const parts = (getComputedStyle(el).backgroundColor.match(/\d+/g) || []).map(Number);
  return parts
    .slice(0, 3)
    .map((n) => n.toString(16).padStart(2, "0"))
    .join("");
};

// Everforest's cream, dark ground, green, blue and yellow. The ground makes the
// sixth colour, so a mark is at most two of these plus its ground.
const marks = ["f0e6d2", "2d353b", "a7c080", "7fbbb3", "dbbc7f"];

// SVG ids are document-wide, and every DiceBear mark names its clip mask the same
// way. A directory page holds fifty of them, so each mark gets its own id.
let drawn = 0;

const render = (el) => {
  if (el.querySelector("svg")) return;
  const seed = el.getAttribute("data-avatar");
  if (!seed) return;
  const svg = createAvatar(shapes, {
    seed,
    size: 40,
    radius: 50,
    backgroundColor: [ground(el)],
    shape1Color: marks,
    shape2Color: marks,
    shape3Color: marks,
  }).toString();
  // The RDF metadata block names the style and its licence. It is identical for
  // every avatar and the licence is in NOTICE, so repeating it fifty times in a
  // directory page would be weight without information.
  el.innerHTML = svg
    .replace(/<metadata[\s\S]*?<\/metadata>/g, "")
    .replace(/viewboxMask/g, `viewboxMask-${++drawn}`);
};

window.VoleAvatars = {
  render,
  renderAll(root) {
    root.querySelectorAll("[data-avatar]").forEach(render);
  },
};
