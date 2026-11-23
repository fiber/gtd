package structure

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// Naming a group of notes without a model: the words that its titles use
// much and the other groups' titles use little.

var stopWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`
		a an and are as at be but by for from has have i if in into is it its me my no not of on or our so that the their them then there
		these they this to up was we were what when where which who will with you your about after all also any been can do does had her
		his how just more most new notes note other out over some than too very via vs
		der die das den dem des ein eine einer einem einen eines und oder aber als am an auf aus bei bin bis bist da dass dein deine
		doch dort du durch er es euch für hat hatte hier ich ihr ihre im in ist ja kann kein keine man mein meine mich mir mit nach
		nicht noch nun nur ob sein seine sich sie sind so über um uns unser unter vom von vor war was wenn wer wie wir wird zu zum zur
		notiz notizen neu neue zum`) {
		m[w] = true
	}
	return m
}()

// labelWords returns the words of a title that can name something: no stop
// words, no bare numbers, at least three letters.
func labelWords(title string) []string {
	var out []string
	for _, w := range words(title) {
		letters := 0
		for _, r := range w {
			if unicode.IsLetter(r) {
				letters++
			}
		}
		if letters >= 3 && !stopWords[w] {
			out = append(out, w)
		}
	}
	return out
}

// Labels names each group by up to n of the words that mark its titles
// off from the others' (term frequency in the group × how few groups use
// the word), the strongest first. A group whose titles have no telling
// word gets an empty label. The result is deterministic.
func Labels(groups [][]string, n int) []string {
	counts := make([]map[string]int, len(groups))
	inGroups := map[string]int{}
	shown := map[string]string{} // the word as first written, for display
	for g, titles := range groups {
		counts[g] = map[string]int{}
		for _, title := range titles {
			seen := map[string]bool{}
			for _, w := range labelWords(title) {
				if !seen[w] { // once per title: a word repeated in one title is still one note
					seen[w] = true
					counts[g][w]++
				}
			}
			for _, raw := range strings.FieldsFunc(title, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
				if low := strings.ToLower(raw); shown[low] == "" {
					shown[low] = raw
				}
			}
		}
		for w := range counts[g] {
			inGroups[w]++
		}
	}
	out := make([]string, len(groups))
	for g := range groups {
		type scored struct {
			w string
			s float64
		}
		var list []scored
		for w, c := range counts[g] {
			if c < 2 && len(groups[g]) > 3 {
				continue // one title's word does not name a group of many
			}
			idf := math.Log(1 + float64(len(groups))/float64(inGroups[w]))
			list = append(list, scored{w, float64(c) * idf})
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].s != list[j].s {
				return list[i].s > list[j].s
			}
			return list[i].w < list[j].w
		})
		var parts []string
		for _, x := range list[:min(n, len(list))] {
			parts = append(parts, shown[x.w])
		}
		out[g] = strings.Join(parts, " · ")
	}
	return out
}
