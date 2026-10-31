#!/usr/bin/env python3
"""Regenerate the vendored Prism assets in server/web/static.

Vole's code browser highlights in the browser (server/web/static/prism-worker.js)
and names the language on the server (server/web/highlight.go). The grammars
themselves are Prism's, vendored so an instance is still one binary and there is
no npm step in this repository:

    prism.min.js              the core build: markup, css, clike, javascript
    prism-manifest.js         language name -> the files that define it, in order
    prism-languages/<id>.js   one Prism component per file, unmodified

The worker starts with the core and the manifest. When a blob or a fenced block
names a language the core does not define, the worker imports exactly that
language's files — usually one, more when the grammar extends something Prism
keeps out of the core (php needs markup-templating, scala needs java, arduino
needs cpp). So a page parses the grammar it shows rather than all of them, and
the manifest's lists are what make that one import.

Dependency order is Prism's, from the "require" graph in components.json: it is
not alphabetical, because markup-templating precedes php, c precedes cpp and zig,
java precedes scala, and css precedes scss. Cycles or unsatisfied requirements
are errors rather than a subtly broken grammar set.

    scripts/vendor-prism.py            write the files
    scripts/vendor-prism.py --check    compare, exit 1 if they differ

Bumping PRISM_VERSION is the whole upgrade: rerun, then run the tests, which hold
the server's extension table (highlight.go) to what the manifest can load.
"""

import argparse
import json
import os
import re
import sys
import urllib.request

PRISM_VERSION = "1.30.0"

CDN = "https://cdnjs.cloudflare.com/ajax/libs/prism/{version}"
RAW = "https://raw.githubusercontent.com/PrismJS/prism/v{version}"

# Languages that ship inside prism.min.js (Prism's "default" build). Every page
# pays for these, so they never appear as a manifest entry of their own.
CORE_LANGUAGES = ("markup", "css", "clike", "javascript")

# Components that change a grammar another component defines instead of
# registering a language name of their own, so no language would import them.
# components.json says what they require, not what they touch, hence the table:
#
#     id: (grammars it inserts into, languages whose output that changes,
#          grammars it only needs present)
#
# The first list decides where the extra sits in a language's entry: right after
# the grammar it rewrites, because a language that extends that grammar clones it
# when it loads (`typescript` copies `javascript`, so js-extras has to have run
# first or the clone has no arrow token). The second list decides which entries
# include it: a language that requires the rewritten grammar inherits the change,
# and js-templates additionally rewrites the tokens of its own aliases. The third
# is the grammars js-templates embeds inside a template string; they are imported
# with it so what a page gets does not depend on what else the page read first.
EXTRAS = {
    "css-extras": (("css",), ("css",), ()),
    "js-extras": (("javascript",), ("javascript", "js"), ()),
    "js-templates": (("javascript",), ("javascript", "js", "typescript", "ts", "jsx", "tsx"),
                     ("markdown", "graphql", "sql")),
    "php-extras": (("php",), ("php",), ()),
    "xml-doc": (("csharp", "fsharp", "vbnet"), ("csharp", "fsharp", "vbnet"), ()),
}

STATIC_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), os.pardir,
                          "server", "web", "static")
LANGUAGES_DIR = "prism-languages"

HEADER = """/* Prism {version}, one file per language, loaded on demand.

   The worker (prism-worker.js) imports prism.min.js — markup, css, clike and
   javascript, Prism's default build — and then this manifest. A language the
   core does not define is imported from prism-languages/ the first time a blob
   or a fenced code block names it, so a page parses the grammar it shows
   instead of all {components} components Prism ships.

   Each entry is a language name to the component files that define it, in
   dependency order: usually just itself, more when a grammar extends something
   Prism keeps out of the core (php needs markup-templating, scala needs java,
   arduino needs cpp). The files are Prism's own minified components, unmodified.

   Vendored rather than fetched so an instance is still one file, and generated
   rather than built: there is no npm build step in this repository. A language
   added here also needs an extension in the server's table (highlight.go), and
   TestPrismLanguagesAreVendored holds the two together. Regenerate with
   scripts/vendor-prism.py. */

"""


def fetch(url):
    request = urllib.request.Request(url, headers={"User-Agent": "vole-vendor-prism"})
    with urllib.request.urlopen(request) as response:
        return response.read()


def component(name):
    return CDN.format(version=PRISM_VERSION) + "/components/prism-" + name + ".min.js"


def requirements(meta, name):
    require = meta[name].get("require")
    if not require:
        return []
    return [require] if isinstance(require, str) else list(require)


def order_languages(meta):
    """Return every non-core language id in dependency order.

    Prism's metadata lists what a grammar needs; a language is emitted after its
    requirements. A missing or circular requirement is a hard error: the manifest
    would load but colour nothing, which is worse than failing here.
    """
    ids = [name for name in meta if name not in CORE_LANGUAGES]
    known = set(ids) | set(CORE_LANGUAGES)
    order, done = [], set()

    def visit(name, stack):
        if name in done:
            return
        if name in stack:
            raise SystemExit("prism: dependency cycle: " + " -> ".join(stack + (name,)))
        for dep in requirements(meta, name):
            if dep not in known:
                raise SystemExit(f"prism: {name} requires {dep}, which Prism does not define")
            if dep not in CORE_LANGUAGES:
                visit(dep, stack + (name,))
        done.add(name)
        order.append(name)

    for name in ids:
        visit(name, ())
    return order


def language_names(source):
    """Every language name a component registers.

    Prism components name their language as `Prism.languages.name=` or, for a
    name that is not an identifier, `Prism.languages["name"]=`. Minified sources
    write `x.languages.name=` against the Prism object, which is why the scan is
    on `languages.` and not on `Prism.languages.`. An alias is registered the same
    way in the component that owns the grammar (`languages.sh=languages.bash`),
    so the component is still the unit the manifest names.
    """
    text = source.decode("utf-8")
    names = set(re.findall(r"\blanguages\.([A-Za-z0-9_$]+)\s*=", text))
    names.update(re.findall(r"\blanguages\[\s*[\"']([^\"']+)[\"']\s*\]\s*=", text))
    return names


def manifest_entries(meta, order, sources, core_names):
    """Map every language name to the component files that define it.

    A name can be registered by more than one component: one aliases it, another
    extends it. The entry is the union of those components and their
    requirements, in Prism's dependency order, so importing every file in it
    always leaves the last definition of the name in place. Components that only
    modify another grammar (EXTRAS) are placed right after the grammar they
    rewrite and included in the entries that inherit the change. Languages that
    are already in the core get an entry only when an extra changes them.
    """
    position = {name: i for i, name in enumerate(order)}
    owners = {}
    for name in order:
        for language in language_names(sources[name]):
            owners.setdefault(language, []).append(name)

    def closure(names):
        needed = set()
        stack = list(names)
        while stack:
            current = stack.pop()
            if current in needed or current in core_names:
                continue
            needed.add(current)
            stack.extend(requirements(meta, current))
        return sorted(needed, key=position.__getitem__)

    def languages_of(components):
        """Every language name this entry defines, requires, or is made of."""
        names = set()
        stack = list(components)
        seen = set()
        while stack:
            current = stack.pop()
            if current in seen:
                continue
            seen.add(current)
            if current in sources:
                names.update(language_names(sources[current]))
            for dep in requirements(meta, current):
                names.add(dep)
                stack.append(dep)
        return names

    extras = {}
    for extra, (mutates, affects, needs) in EXTRAS.items():
        if extra not in meta:
            raise SystemExit(f"prism: the extra {extra} is no longer a Prism component")
        for name in mutates:
            if name not in core_names and name not in position:
                raise SystemExit(f"prism: the extra {extra} rewrites {name}, which nothing defines")
        extras[extra] = (mutates, set(affects), closure(
            name for need in needs for name in owners.get(need, ())))

    entries = {}
    for language in list(owners) + sorted(core_names):
        components = set(closure(owners.get(language, ())))
        names = languages_of(components) | {language}
        placed = {name: position[name] * 100 for name in components}
        for extra, (mutates, affects, needs) in extras.items():
            if not affects & names:
                continue
            # After every grammar the extra rewrites, and before anything that
            # loads later and could clone it. Core grammars are all in
            # prism.min.js, so they sit before every component.
            anchor = max(position.get(name, -1) * 100 for name in mutates)
            # js-templates decides which languages it can embed inside a template
            # string when it loads, so the grammars it needs go just before it.
            start = anchor + 50 - len(needs)
            for offset, name in enumerate(needs):
                components.add(name)
                placed[name] = start + offset
            placed[extra] = anchor + 50
            components.add(extra)
        if not components:
            continue
        entries[language] = sorted(components, key=lambda name: (placed[name], name))
    return entries


def build():
    meta = json.loads(fetch(RAW.format(version=PRISM_VERSION) + "/components.json"))["languages"]
    meta.pop("meta", None)
    order = order_languages(meta)

    core = fetch(CDN.format(version=PRISM_VERSION) + "/prism.min.js")
    license_text = fetch(RAW.format(version=PRISM_VERSION) + "/LICENSE")
    sources = {name: fetch(component(name)) for name in order}

    entries = manifest_entries(meta, order, sources, language_names(core))
    # Only components some entry imports are vendored: one that registers no name
    # and is required by nothing is dead weight Prism would ship and nobody would
    # load. A component in that position is either an extra the table above has
    # not been taught yet or a language that lost its last name, and both are
    # worth stopping for.
    used = sorted({name for files in entries.values() for name in files})
    dangling = [name for name in order if name not in used]
    if dangling:
        raise SystemExit(
            "prism: these components are not imported by any language entry: "
            + ", ".join(dangling)
            + "\nadd each to EXTRAS with the languages it modifies")

    manifest = HEADER.format(version=PRISM_VERSION, components=len(used))
    manifest += "self.PRISM_LANGUAGES = " + json.dumps(entries, sort_keys=True, separators=(",", ":")) + ";\n"

    files = {
        "prism.min.js": core,
        "prism.LICENSE": license_text,
        "prism-manifest.js": manifest.encode("utf-8"),
    }
    for name in used:
        files[LANGUAGES_DIR + "/" + name + ".js"] = sources[name]
    return files, len(entries), len(used)


def stray_files(files):
    """Files under prism-languages/ that the manifest no longer names."""
    directory = os.path.join(STATIC_DIR, LANGUAGES_DIR)
    if not os.path.isdir(directory):
        return []
    return [name for name in sorted(os.listdir(directory))
            if LANGUAGES_DIR + "/" + name not in files]


def check(files, languages, components):
    stale = []
    for name, want in files.items():
        path = os.path.join(STATIC_DIR, name)
        try:
            with open(path, "rb") as handle:
                have = handle.read()
        except FileNotFoundError:
            stale.append(f"{name} is missing")
            continue
        if have != want:
            stale.append(f"{name} differs ({len(have)} bytes vendored, {len(want)} upstream)")
    for name in stray_files(files):
        stale.append(f"{LANGUAGES_DIR}/{name} is not named by the manifest")
    if stale:
        for line in stale:
            print("stale:", line, file=sys.stderr)
        print("run scripts/vendor-prism.py to regenerate", file=sys.stderr)
        return 1
    print(f"ok: Prism {PRISM_VERSION} assets match ({languages} languages, {components} components)")
    return 0


def write(files, languages, components):
    for name, body in files.items():
        path = os.path.join(STATIC_DIR, name)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "wb") as handle:
            handle.write(body)
        print(f"wrote {os.path.relpath(path)} ({len(body)} bytes)")
    for name in stray_files(files):
        os.remove(os.path.join(STATIC_DIR, LANGUAGES_DIR, name))
        print(f"removed {LANGUAGES_DIR}/{name}")
    print(f"Prism {PRISM_VERSION}: {languages} languages from {components} components")
    return 0


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--check", action="store_true",
                        help="verify the committed files instead of writing them")
    args = parser.parse_args()

    files, languages, components = build()
    if args.check:
        return check(files, languages, components)
    return write(files, languages, components)


if __name__ == "__main__":
    sys.exit(main())
