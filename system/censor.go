package system

import "strings"

var profaneWords = []string{"kerfuffle", "sharbert", "fornax"}

func CensorString(s string) string {

	words := strings.Split(s, " ")

	for i, word := range words {
		for _, profaneWord := range profaneWords {
			if strings.Contains(strings.ToLower(word), profaneWord) {
				words[i] = strings.Repeat("*", 4)
			}
		}
	}

	return strings.Join(words, " ")
}
