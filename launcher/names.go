package main

// Name moderation. The blocked words are rot13 here so the public source does
// not spell them out.

import (
	"fmt"
	"regexp"
	"strings"
)

var nameShape = regexp.MustCompile(`^[A-Za-z0-9_-]{3,14}$`)

func rot13(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' {
			return 'a' + (c-'a'+13)%26
		}
		return c
	}, s)
}

// blocked anywhere in a name.
var badAnywhere = wordRes("shpx shx shpxre fuvg phag ovgpu avttre avttn avtre snttbg snt ergneq juber fyhg onfgneq nffubyr nefrubyr qvpx pbpx chffl cravf intvan cbea uvgyre anmv encr encvfg crqb cnrqb xvxr puvax jrgonpx orner genaal qlxr jnax gjng obyybpx wvmm qvyqb oybjwbo ubeal xxx tbbx enturnq gbjryurnq fzhg zbyrfg cuhpx shd shx")

// blocked only as a whole word of the name (too common inside harmless ones).
var badWhole = wordRes("nff nffrf phz gvg gvgf nany nahf frk fcvp pbba ubr ubrf avt xxx fgsh jgs cvff qnza penc")

// harmless words that contain a blocked one; cut out before matching.
var allowed = []string{"scunthorpe", "dickens", "dickinson", "dickson", "hancock", "hitchcock", "woodcock", "babcock", "gamecock", "peacock", "cockpit", "cocktail", "cockburn", "cockatoo", "raccoon", "racoon", "tycoon", "cocoon", "grape", "drape", "scrape", "trapeze", "therapist", "nigeria", "nigerian", "shiitake", "shitake", "swank", "twatch", "saltwater", "flashlight", "mishit", "basement"}

// wordRes turns each word into a pattern that also catches repeated letters.
func wordRes(list string) []*regexp.Regexp {
	var o []*regexp.Regexp
	for _, w := range strings.Fields(rot13(list)) {
		p := ""
		for i := 0; i < len(w); {
			j := i
			for j < len(w) && w[j] == w[i] {
				j++
			}
			p += string(w[i]) + "{" + string(rune('0'+j-i)) + ",}"
			i = j
		}
		o = append(o, regexp.MustCompile(p))
	}
	return o
}

var camel = regexp.MustCompile(`([a-z])([A-Z])`)

func leet(s, one string) string {
	return strings.NewReplacer("0", "o", "1", one, "3", "e", "4", "a", "5", "s", "7", "t", "8", "b", "9", "g").Replace(s)
}

// rudeName reports whether a name has profanity or a slur in it.
func rudeName(name string) bool {
	low := strings.ToLower(name)
	joined := strings.NewReplacer("_", "", "-", "", " ", "").Replace(low)
	tokens := strings.FieldsFunc(strings.ToLower(camel.ReplaceAllString(name, "$1 $2")), func(c rune) bool { return c == '_' || c == '-' || c == ' ' })
	// numbers at either end are decoration, not leetspeak
	tokens = append(tokens, joined, strings.Trim(joined, "0123456789"))
	for _, t := range append([]string(nil), tokens...) {
		tokens = append(tokens, strings.Trim(t, "0123456789"))
	}
	for _, one := range []string{"i", "l"} {
		s := leet(joined, one)
		for _, a := range allowed {
			s = strings.ReplaceAll(s, a, ".")
		}
		for _, re := range badAnywhere {
			if re.MatchString(s) {
				return true
			}
		}
		for _, t := range tokens {
			t = leet(t, one)
			for _, re := range badWhole {
				if m := re.FindString(t); m != "" && m == t {
					return true
				}
			}
		}
	}
	return false
}

// checkName says what is wrong with a new username, or "".
func checkName(s string) string {
	switch {
	case !nameShape.MatchString(s):
		return "Names are 3 to 14 letters, numbers, _ or -."
	case rudeName(s):
		return "That name isn't allowed. Pick another one."
	}
	return ""
}

// showVs cleans the opponent line ("Name#TAG 1000") a room owner sent.
func showVs(s string) string {
	name, rest, ok := strings.Cut(s, "#")
	tag, rating, _ := strings.Cut(rest, " ")
	if !ok {
		return "Player"
	}
	out := showName(name, cleanName(tag))
	if n := atoi(rating); n > 0 {
		out += " " + fmt.Sprint(n)
	}
	return out
}

// showName is how somebody else appears: Name#TAG, with bad names hidden.
func showName(name, tag string) string {
	name, _, _ = strings.Cut(name, "#")
	if checkName(name) != "" {
		name = "Player"
	}
	return name + "#" + tag
}
