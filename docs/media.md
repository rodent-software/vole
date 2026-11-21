# Media previews

A repository holds more than source text. Vole shows a picture or a 3D model on
the surfaces that read a file: the code browser, a commit or compare diff, and
the Files tab of a change request. Markdown files use the same image support.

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

The viewer runs in the browser and needs only the file: drag to orbit, scroll or
pinch to zoom, and use the buttons to reset the view or toggle a wireframe. It is
loaded on demand, so a page without a model downloads none of it. Without
JavaScript or WebGL, the file's download link stays visible.

A `.gltf` may name buffers and textures beside it; they are fetched through the
same raw path. A companion `.mtl` for an `.obj` is not loaded, so an OBJ arrives
as geometry with a plain material.

Compressed glTF assets are not supported. A model that uses Draco, KTX2, or
meshopt reports that it could not be loaded and keeps its download link.

A model larger than 64 MiB is a download rather than an inline preview.
