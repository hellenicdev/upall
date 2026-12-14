package apps

import (
	"encoding/csv"
	"strings"
)

// parseImageNames reads the CSV produced by `tasklist /FO CSV /NH`.
func parseImageNames(out string) (map[string]bool, error) {
	reader := csv.NewReader(strings.NewReader(out))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	records, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(records))
	for _, record := range records {
		if len(record) == 0 {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(record[0]))
		if name != "" && !strings.HasPrefix(name, "info:") {
			names[name] = true
		}
	}
	return names, nil
}
