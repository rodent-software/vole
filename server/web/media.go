package web

// Media previews. A blob whose name says it is an image is served as that image,
// so the <img> a README already emits works and the source view can show the
// picture. Everything else keeps text/plain: a blob is untrusted bytes, and
// serving an HTML file as text/html would run it on this origin.
//
// The list is an allowlist rather than mime.TypeByExtension because the type
// decides whether a browser treats the response as a document. An extension a
// browser does not decode as an image is not on it, so a `.html` blob stays
// text and a `.txt` blob that happens to hold markup cannot be sniffed as one.

import (
	"path"
	"strings"
)

// maxMediaPreviewBytes bounds the picture the source view loads in place. The
// raw route streams anything, but asking a browser to decode a 500 MiB image is
// a way to freeze a tab; a file that size is a download.
const maxMediaPreviewBytes = 32 << 20

// maxModelPreviewBytes bounds the mesh the viewer holds in memory. A part past
// this is a download; drawing it would cost the reader more than it shows.
const maxModelPreviewBytes = 64 << 20

// imageTypes maps the extensions a browser decodes to the type it must be told.
var imageTypes = map[string]string{
	".avif": "image/avif",
	".bmp":  "image/bmp",
	".gif":  "image/gif",
	".ico":  "image/x-icon",
	".jpeg": "image/jpeg",
	".jpg":  "image/jpeg",
	".png":  "image/png",
	".svg":  "image/svg+xml",
	".webp": "image/webp",
}

// modelType is what the viewer needs to draw one model format: the loader key
// the browser picks, and the type a download is served as. None of these types
// is a document, and raw marks every response nosniff, so a model is never
// rendered as one.
type modelType struct {
	format string
	media  string
}

var modelTypes = map[string]modelType{
	".3mf":  {format: "3mf", media: "model/3mf"},
	".glb":  {format: "glb", media: "model/gltf-binary"},
	".gltf": {format: "gltf", media: "model/gltf+json"},
	".obj":  {format: "obj", media: "model/obj"},
	".stl":  {format: "stl", media: "model/stl"},
}

// isImage reports whether a path names a picture the web views preview.
func isImage(p string) bool {
	_, ok := imageTypes[strings.ToLower(path.Ext(p))]
	return ok
}

// isModel reports whether a path names a 3D model the viewer can draw.
func isModel(p string) bool {
	_, ok := modelTypes[strings.ToLower(path.Ext(p))]
	return ok
}

// modelFormat is the loader key the browser uses for a model path.
func modelFormat(p string) string {
	return modelTypes[strings.ToLower(path.Ext(p))].format
}

// isSVG reports whether a path is an SVG, which is the one image that is also a
// document and so needs a policy of its own when served.
func isSVG(p string) bool {
	return strings.EqualFold(path.Ext(p), ".svg")
}

// rawContentType names a raw blob for the browser. Only an allowed image gets a
// type a browser acts on; a model gets its real media type, which no browser
// renders; a text file, including one that contains HTML, stays text/plain.
func rawContentType(p string) string {
	ext := strings.ToLower(path.Ext(p))
	if t, ok := imageTypes[ext]; ok {
		return t
	}
	if m, ok := modelTypes[ext]; ok {
		return m.media
	}
	return "text/plain; charset=utf-8"
}
