// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
)

// Screenshot tools include image bytes only for callers that can show them
// as images (MCP and ACP clients). Zakura's own runs get the saved workspace
// path, so base64 never lands in a model's text context.
type toolImagesKey struct{}

func withToolImages(ctx context.Context) context.Context {
	return context.WithValue(ctx, toolImagesKey{}, true)
}

func wantsToolImages(ctx context.Context) bool {
	want, _ := ctx.Value(toolImagesKey{}).(bool)
	return want
}

// splitToolImage removes a tool result's "image" {mimeType,data} field and
// returns it as MCP image content. Results without one are returned as is.
func splitToolImage(raw json.RawMessage) (json.RawMessage, []map[string]any) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj["image"] == nil {
		return raw, nil
	}
	var image struct {
		MimeType string `json:"mimeType"`
		Data     string `json:"data"`
	}
	if json.Unmarshal(obj["image"], &image) != nil || image.Data == "" || image.MimeType == "" {
		return raw, nil
	}
	delete(obj, "image")
	stripped, err := json.Marshal(obj)
	if err != nil {
		return raw, nil
	}
	return stripped, []map[string]any{{"type": "image", "data": image.Data, "mimeType": image.MimeType}}
}

// toolImageOutputSchema describes the optional image field; MCP callers get it
// as image content instead of inside the structured result.
func toolImageOutputSchema() map[string]any {
	schema := objectOutputSchema(map[string]any{
		"mimeType": map[string]any{"type": "string", "description": "Image MIME type."},
		"data":     map[string]any{"type": "string", "description": "Base64 image bytes."},
	}, "mimeType", "data")
	schema["description"] = "The screenshot itself, only for MCP callers, which receive it as image content."
	return schema
}

func browserSnapshotOutputSchema() map[string]any {
	return objectOutputSchema(map[string]any{
		"ok":            map[string]any{"type": "boolean", "description": "True when the page was read."},
		"url":           map[string]any{"type": "string", "description": "Current page URL."},
		"title":         map[string]any{"type": "string", "description": "Document title."},
		"text":          map[string]any{"type": "string", "description": "Visible page text (up to 6000 characters)."},
		"textTruncated": map[string]any{"type": "boolean", "description": "True when the page text was longer."},
		"elements": map[string]any{"type": "array", "description": "Interactive elements, those in the viewport first (up to 150).", "items": objectOutputSchema(map[string]any{
			"ref":       map[string]any{"type": "string", "description": "Ref for browser_click / browser_type, valid until the page navigates."},
			"role":      map[string]any{"type": "string", "description": "ARIA role or tag name (a, button, input, ...)."},
			"name":      map[string]any{"type": "string", "description": "Accessible name or visible label."},
			"type":      map[string]any{"type": "string", "description": "Input type for input elements."},
			"href":      map[string]any{"type": "string", "description": "Link target for links."},
			"value":     map[string]any{"type": "string", "description": "Current field value (never for passwords)."},
			"disabled":  map[string]any{"type": "boolean", "description": "True when the element is disabled."},
			"offscreen": map[string]any{"type": "boolean", "description": "True when the element is outside the viewport (clicking scrolls to it)."},
		}, "ref", "role", "name")},
		"elementsTruncated": map[string]any{"type": "boolean", "description": "True when more elements exist than were listed."},
	}, "ok", "url", "title", "text", "elements")
}
