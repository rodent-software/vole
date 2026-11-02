/*! Vole avatars: a landscape drawn by DiceBear core 9.3.1.
 *
 *  DiceBear is MIT (see server/web/static/dicebear.LICENSE); the Landscape style
 *  below is part of Vole and carries the same licence as the rest of the program
 *  (Apache-2.0).
 *
 *  Built with esbuild. To rebuild after changing the palette or the versions:
 *
 *    mkdir -p /tmp/dicebear && cd /tmp/dicebear && npm init -y
 *    npm i @dicebear/core@9.3.1 esbuild@0.25.9
 *    npx esbuild /path/to/scripts/avatars-entry.js \
 *      --bundle --minify --format=iife \
 *      --outfile=/path/to/server/web/static/dicebear-avatars.min.js
 *
 *  Then run `vole workflow run verify` so the licence inventory is checked. */
import { createAvatar } from "@dicebear/core";

// The disc in the sky, from the Everforest palette. In a dark theme it is the
// moon: pale cream, near-white and a cool grey. In a light theme it is the sun:
// cream, yellow and the warm orange of a low sunset.
const sunColors = ["f0e6d2", "dbbc7f", "e69875"];
const moonColors = ["f0e6d2", "e7e8ea", "cdd6d5"];

// Full daylight would wash out at 20px and read as a pastel dot; this is the
// last hour of it. The mark is drawn in the 100-unit box DiceBear gives a style,
// and the ground comes from the element so vole.css stays the only palette: the
// sky is the account's tone and the hills are steps darker than it, which is what
// makes a landscape read at 17px without an outline.
const depth = [0.34, 0.5, 0.62];

const shade = (hex, step) => {
  const n = parseInt(hex, 16);
  const channel = (v) => Math.round(v * (1 - step)).toString(16).padStart(2, "0");
  return channel((n >> 16) & 255) + channel((n >> 8) & 255) + channel(n & 255);
};

// DiceBear ships no landscape style, so this one is Vole's. It uses only the
// engine's contract — a seeded prng, the declared options, and a body for the
// 100×100 box — so seeding, the option handling and the viewBox are still
// DiceBear's.
const landscape = {
  meta: {
    title: "Landscape",
    source: "https://github.com/rodent-software/vole",
    creator: "Vole",
    license: { name: "Apache-2.0", url: "https://www.apache.org/licenses/LICENSE-2.0" },
  },
  schema: {
    type: "object",
    properties: {
      skyColor: { type: "array", items: { type: "string" }, default: ["6b7561"] },
      discColor: { type: "array", items: { type: "string" }, default: sunColors },
      hillCount: { type: "array", items: { type: "integer", minimum: 2, maximum: 3 }, default: [2, 3] },
    },
  },
  create({ prng, options }) {
    const sky = prng.pick(options.skyColor ?? ["6b7561"], "6b7561");
    const discs = options.discColor ?? sunColors;
    const hills = prng.pick(options.hillCount ?? [2, 3], 2);
    const body = [`<rect width="100" height="100" fill="#${sky}"/>`];

    // The sun or moon sits above the highest ridge: the tallest a hill may rise
    // is 66, so the highest a ridge can reach is y=34 and the disc never sets
    // behind it.
    body.push(
      `<circle cx="${prng.integer(16, 84)}" cy="${prng.integer(18, 32)}" r="${prng.integer(6, 10)}" fill="#${prng.pick(discs)}"/>`,
    );

    // Each hill is a circle whose centre is below the box, so only the ridge
    // shows. Drawing them back to front, each a step darker, gives the depth.
    for (let i = 0; i < hills; i++) {
      const r = prng.integer(70, 130);
      const rise = prng.integer(40, 66) - i * prng.integer(5, 10);
      body.push(
        `<circle cx="${prng.integer(-20, 120)}" cy="${100 + r - rise}" r="${r}" fill="#${shade(sky, depth[i])}"/>`,
      );
    }
    return { attributes: { viewBox: "0 0 100 100" }, body: body.join("") };
  },
};

// The ground comes from the element, not from this file: vole.css owns the seven
// Everforest grounds, and reading the computed colour keeps the initial the
// server renders and the finished landscape on the same sky.
const ground = (el) => {
  const parts = (getComputedStyle(el).backgroundColor.match(/\d+/g) || []).map(Number);
  if (parts.length < 3) return "";
  return parts
    .slice(0, 3)
    .map((n) => n.toString(16).padStart(2, "0"))
    .join("");
};

// The theme is on <html> and one of the six Everforest variants, because
// theme.js resolves "system" to a concrete one before the first paint.
const moonlit = () => (document.documentElement.getAttribute("data-theme") || "").includes("dark");

const render = (el) => {
  if (el.querySelector("svg")) return;
  const seed = el.getAttribute("data-avatar");
  if (!seed) return;
  const sky = ground(el);
  const svg = createAvatar(landscape, {
    seed,
    size: 40,
    // The rounded square is the element's border-radius. DiceBear's clip mask
    // would be a circle, and it is also the one thing it puts an id on.
    clip: false,
    backgroundColor: [],
    skyColor: sky ? [sky] : undefined,
    discColor: moonlit() ? moonColors : sunColors,
    hillCount: [2, 3],
  }).toString();
  // The RDF block names the style and its licence. It is identical for every
  // avatar, so repeating it fifty times on a directory page is weight without
  // information; the licence is in NOTICE. No viewBox mask either: the square
  // picture is rounded by the element's border-radius, so a mark carries no id
  // that fifty neighbours would have to share.
  el.innerHTML = svg.replace(/<metadata[\s\S]*?<\/metadata>/g, "");
};

window.VoleAvatars = {
  render,
  renderAll(root) {
    root.querySelectorAll("[data-avatar]").forEach(render);
  },
};
