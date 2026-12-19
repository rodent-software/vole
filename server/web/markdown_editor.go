package web

// markdownEditor is the shared long-form writing control: a textarea with a
// Write/Preview switch, a small formatting toolbar, and optional attachment
// picking inside the same frame. The template renders the accessible markup;
// static/app.js adds the preview fetch, editing actions, drag/drop, and file
// chips. With scripts off the textarea and file input still work as ordinary
// form controls.

type markdownEditorView struct {
	ID          string
	Name        string
	Value       string
	Placeholder string
	Label       string
	AriaLabel   string
	PreviewURL  string
	PreviewBase string
	Attachments bool
	Required    bool
	Autofocus   bool
	Compact     bool
	MaxLength   int
}

// markdownEditor builds the template data for one editor. repo is the page's
// repository name, used for the preview endpoint; previewBase is the attachment
// URL prefix for an existing issue, change, or comment, and is empty when the
// item does not exist yet.
func markdownEditor(repo, id, name, value, placeholder, label, ariaLabel, previewBase string, attachments, required, autofocus, compact bool) markdownEditorView {
	if ariaLabel == "" {
		ariaLabel = label
	}
	return markdownEditorView{
		ID:          id,
		Name:        name,
		Value:       value,
		Placeholder: placeholder,
		Label:       label,
		AriaLabel:   ariaLabel,
		PreviewURL:  "/" + repo + "/markdown/preview",
		PreviewBase: previewBase,
		Attachments: attachments,
		Required:    required,
		Autofocus:   autofocus,
		Compact:     compact,
	}
}

// markdownEditorLimit is markdownEditor with an explicit client-side size cap,
// used by the fields whose handler also validates a byte limit.
func markdownEditorLimit(repo, id, name, value, placeholder, label, ariaLabel, previewBase string, attachments, required, autofocus, compact bool, maxLength int) markdownEditorView {
	v := markdownEditor(repo, id, name, value, placeholder, label, ariaLabel, previewBase, attachments, required, autofocus, compact)
	v.MaxLength = maxLength
	return v
}
