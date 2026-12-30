// Package locales shares the web app's languages and messages with the server.
package locales

import (
	"embed"
	"encoding/json"
)

//go:embed languages.json ??.json ??-??.json
var Files embed.FS

type Language struct {
	Code string
	Dir  string
}

func Languages() []Language {
	data, err := Files.ReadFile("languages.json")
	if err != nil {
		panic(err)
	}
	var list []Language
	if err := json.Unmarshal(data, &list); err != nil {
		panic(err)
	}
	return list
}
