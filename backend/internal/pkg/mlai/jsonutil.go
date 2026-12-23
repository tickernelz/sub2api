package mlai

import "github.com/tidwall/sjson"

func removeJSONField(body []byte, path string) []byte {
	updated, err := sjson.DeleteBytes(body, path)
	if err != nil {
		return body
	}
	return updated
}
