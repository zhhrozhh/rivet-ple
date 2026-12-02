package engine

import "encoding/json"

// Split preview tool results into prompt metadata and native image payloads
// for CLI providers whose tool loop is driven by Rivet.
func PreviewResults(results []Result) ([]Result, []string) {
	clean := append([]Result(nil), results...)
	var images []string
	for i, r := range results {
		if r.Name != "inspect_view" {
			continue
		}
		var receipt struct {
			Content []struct{ Type, MimeType, Data string }
		}
		if json.Unmarshal(r.Value, &receipt) != nil {
			continue
		}
		for _, b := range receipt.Content {
			if b.Type == "image" && b.MimeType == "image/png" && b.Data != "" {
				index := len(images)
				images = append(images, b.Data)
				clean[i].Value, _ = json.Marshal(map[string]int{"attached_image": index})
				break
			}
		}
	}
	return clean, images
}

// ResultReceipts retains order and provider IDs without echoing model-generated arguments.
func ResultReceipts(results []Result) []map[string]interface{} {
	receipts := make([]map[string]interface{}, 0, len(results))
	for i, r := range results {
		receipts = append(receipts, map[string]interface{}{"index": i, "id": r.ID, "name": r.Name, "value": r.Value})
	}
	return receipts
}
