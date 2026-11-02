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

// Back to front, each hill is a palette hue shaded a step toward the theme's ink,
// so the depth reads without an outline.
const depth = [0.4, 0.56, 0.68];

const shade = (hex, step, ink) => {
  const a = parseInt(hex, 16);
  const b = parseInt(ink, 16);
  const channel = (shift) => {
    const va = (a >> shift) & 255;
    const vb = (b >> shift) & 255;
    return Math.round(va + (vb - va) * step).toString(16).padStart(2, "0");
  };
  return channel(16) + channel(8) + channel(0);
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
      palette: { type: "array", items: { type: "string" }, default: [] },
      ink: { type: "string", default: "272e33" },
      discColor: { type: "array", items: { type: "string" }, default: ["f0e6d2"] },
      hillCount: { type: "array", items: { type: "integer", minimum: 2, maximum: 3 }, default: [2, 3] },
    },
  },
  create({ prng, options }) {
    const sky = prng.pick(options.skyColor ?? ["6b7561"], "6b7561");
    const ink = options.ink ?? "272e33";
    const discs = options.discColor ?? ["f0e6d2"];
    const hills = prng.pick(options.hillCount ?? [2, 3], 2);
    const body = [`<rect width="100" height="100" fill="#${sky}"/>`];

    // Hills take hues from the rest of the palette, never the sky's own, so every
    // mark has at least two colours. Shuffling keeps the pairing stable per seed
    // while making it depend on the name rather than on the sky alone.
    const ground = (options.palette ?? []).filter((c) => c && c !== sky);
    for (let i = ground.length - 1; i > 0; i--) {
      const j = prng.integer(0, i);
      [ground[i], ground[j]] = [ground[j], ground[i]];
    }

    // The sun or moon sits above the highest ridge: the tallest a hill may rise
    // is 66, so the highest a ridge can reach is y=34 and the disc never sets
    // behind it.
    body.push(
      `<circle cx="${prng.integer(16, 84)}" cy="${prng.integer(18, 32)}" r="${prng.integer(6, 10)}" fill="#${prng.pick(discs)}"/>`,
    );

    // Each hill is a circle whose centre is below the box, so only the ridge
    // shows. Back to front, each one is a palette hue shaded toward the ink.
    for (let i = 0; i < hills; i++) {
      const r = prng.integer(70, 130);
      const rise = prng.integer(40, 66) - i * prng.integer(5, 10);
      const hue = ground.length ? ground[i % ground.length] : sky;
      body.push(
        `<circle cx="${prng.integer(-20, 120)}" cy="${100 + r - rise}" r="${r}" fill="#${shade(hue, depth[i], ink)}"/>`,
      );
    }
    return { attributes: { viewBox: "0 0 100 100" }, body: body.join("") };
  },
};

// getComputedStyle serializes a resolved colour two ways: rgb()/rgba() for a
// legacy sRGB value, and color(srgb r g b) with components in 0..1 when the value
// came through color-mix(). Reading "the first three numbers" therefore splits
// 0.571765 into 0 and 571765 and builds a six-digit-looking string that is not a
// colour; the browser then paints the sky black. Parse both forms, and clamp,
// because color() components are floats.
const toHex = (value) => {
  const text = value.trim();
  const srgb = /^color\(srgb\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)/.exec(text);
  if (srgb) {
    return [1, 2, 3]
      .map((i) => Math.round(Math.min(1, Math.max(0, parseFloat(srgb[i]))) * 255))
      .map((n) => n.toString(16).padStart(2, "0"))
      .join("");
  }
  const legacy = /^rgba?\(([^)]+)\)/.exec(text);
  if (legacy) {
    const parts = legacy[1].split(/[\s,/]+/).filter(Boolean).map(Number);
    if (parts.length >= 3) {
      return parts
        .slice(0, 3)
        .map((n) => Math.round(Math.min(255, Math.max(0, n))))
        .map((n) => n.toString(16).padStart(2, "0"))
        .join("");
    }
  }
  return "";
};

// A custom property can hold a color-mix(), and getComputedStyle reads that back
// as text rather than as a colour. One hidden element resolves any of them to the
// colour the browser actually paints, so the palette follows the theme exactly.
let probe;
const resolve = (name) => {
  if (!probe) {
    probe = document.createElement("span");
    probe.hidden = true;
    document.body.appendChild(probe);
  }
  probe.style.color = `var(${name})`;
  return toHex(getComputedStyle(probe).color);
};

// The palette follows the active Everforest variant, so it is resolved once per
// theme and read again when the theme changes (app.js redraws the avatars).
let cached = { theme: null, palette: [], ink: "", discs: [] };
const themePalette = () => {
  const theme = document.documentElement.getAttribute("data-theme") || "";
  if (cached.theme === theme) return cached;
  const palette = [];
  for (let i = 1; i <= 7; i++) {
    const colour = resolve(`--av-c${i}`);
    if (colour) palette.push(colour);
  }
  cached = {
    theme,
    palette,
    ink: resolve("--av-ink") || "272e33",
    discs: [resolve("--av-disc-1"), resolve("--av-disc-2"), resolve("--av-disc-3")].filter(Boolean),
  };
  return cached;
};

// The sky comes from the element, not from this file: vole.css and everforest.css
// own the seven grounds, and reading the computed colour keeps the initial the
// server renders and the finished landscape on the same sky.
const ground = (el) => toHex(getComputedStyle(el).backgroundColor);

const render = (el) => {
  if (el.querySelector("svg")) return;
  const seed = el.getAttribute("data-avatar");
  if (!seed) return;
  const sky = ground(el);
  const theme = themePalette();
  const svg = createAvatar(landscape, {
    seed,
    size: 40,
    // The rounded square is the element's border-radius. DiceBear's clip mask
    // would be a circle, and it is also the one thing it puts an id on.
    clip: false,
    backgroundColor: [],
    skyColor: sky ? [sky] : undefined,
    palette: theme.palette,
    ink: theme.ink,
    discColor: theme.discs.length ? theme.discs : undefined,
    hillCount: [2, 3],
  }).toString();
  // The RDF block names the style and its licence. It is identical for every
  // avatar, so repeating it fifty times on a directory page is weight without
  // information; the licence is in NOTICE.
  el.innerHTML = svg.replace(/<metadata[\s\S]*?<\/metadata>/g, "");
};

window.VoleAvatars = {
  render,
  renderAll(root) {
    root.querySelectorAll("[data-avatar]").forEach(render);
  },
};
