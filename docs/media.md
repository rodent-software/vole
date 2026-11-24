# Media previews

A repository holds more than source text. Vole shows a picture or a 3D model on
the surfaces that read a file: the code browser, a commit or compare diff, and
the Files tab of a change request. Markdown files use the same image and model
support.

Nothing has to be rendered. A format with no useful source view (a PNG, a binary
STL) is shown in place of the source table. A text format that is also a model or
an image (SVG, OBJ, ASCII STL, glTF) keeps its source view and gains a `preview`
toggle, because the bytes are still the file.

## Images

| Extensions | Served as |
|---|---|
| `.png` | `image/png` |
| `.jpg` `.jpeg` | `image/jpeg` |
| `.gif` | `image/gif` |
| `.webp` | `image/webp` |
| `.avif` | `image/avif` |
| `.bmp` | `image/bmp` |
| `.ico` | `image/x-icon` |
| `.svg` | `image/svg+xml` |

Raw bytes are served with the image's type, so an `<img>` works. Every other
extension stays `text/plain` and the response is `nosniff`, so an HTML file in a
repository is never rendered on the forge's origin. An SVG opened directly is
made inert by a Content-Security-Policy; as an image it renders normally.

In a Markdown document, an image path is resolved against the document, not the
page it is rendered on. A README beside `images/board.png` names that path. The
instance introduction resolves `assets/...` to the customization assets; see
[Instance customization](reference/instance-customization.md#images-in-the-introduction).

An image larger than 32 MiB is a download rather than an inline preview.

## 3D models

| Extension | Format |
|---|---|
| `.stl` | STL, binary or ASCII |
| `.obj` | Wavefront OBJ geometry |
| `.gltf` | glTF (JSON) |
| `.glb` | glTF (binary) |
| `.3mf` | 3D Manufacturing Format |

The viewer runs in the browser and needs only the file. Drag to turn the model,
which has no stop: a drag rolls it about the screen's own axes, so it can be
turned over in any direction rather than orbiting to a pole. A gesture commits
to the axis it starts on, so a mostly horizontal drag stays horizontal. Scroll,
pinch, or use the + and − buttons to zoom; Front, Top and Right put a known side
toward you; the remaining buttons reset the view and toggle a wireframe. On a
diff the before and after models turn together, and Sync turns that link off for
a reader who wants each side at its own angle. It is loaded on demand, so a page
without a model downloads none of it. Without JavaScript or WebGL, the file's
download link stays visible.

A Markdown document names a model the same way it names a picture: a relative
image path whose extension is on the list above. A README can therefore show an
assembly beside the prose. The image's alt text labels the preview, and the
file's name is what the fallback offers to download. A path in a document that
has no place in a tree — an issue body, the instance introduction — stays an
image, because there is no raw route behind it for the viewer to fetch.

A `.gltf` may name buffers and textures beside it; they are fetched through the
same raw path. A companion `.mtl` for an `.obj` is not loaded, so an OBJ arrives
as geometry with a plain material.

Compressed glTF assets are not supported. A model that uses Draco, KTX2, or
meshopt reports that it could not be loaded and keeps its download link.

A model larger than 64 MiB is a download rather than an inline preview in the
code browser, which reads the file's size before rendering. A Markdown document
is rendered from its text alone, so the path is all that decides there: a
README's model is offered to the viewer whatever its size.
