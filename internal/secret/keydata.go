package secret

import "regexp"

// How sure it is that text holds data of a key.
const (
	unlikely = iota
	possible
	likely
)

const (
	// closeBy is where key data starts after a first line that is more than
	// mentioned, with room for the headers of the key or the times of a log.
	closeBy = 500
	// stretch is how many characters are looked at together when lines are short.
	stretch = 64
)

// lone finds a word that has the line after the first one of a key for itself.
var lone = regexp.MustCompile(`^[^A-Za-z0-9\r\n\\]*(?:[\r\n]+|(?:\\+[rn])+)[ \t"'>|]*([A-Za-z0-9+/]+)(?:=|[^A-Za-z0-9 ]*(?:[\r\n\\]|$))`)

// keyData says whether what follows the first line of a key is its data.
//
// Key data is random, so it changes between small letters, capitals and digits
// all the time. Words, names in code, paths and hashes do not. This is counted
// over the characters of the data alone, so it does not matter what a notation
// puts between or around them, or how long its lines are.
func keyData(rest []byte) int {
	near := rest[:min(len(rest), closeBy)]
	random, odd, _ := scan(near)
	if m := lone.FindSubmatch(near); m != nil {
		// It may be the little that is left of a key that was cut off early.
		var c changes
		capitals := true
		for _, b := range m[1] {
			c.add(b)
			capitals = capitals && classOf(b) == capital
		}
		// Names in code and of products mix small letters and capitals, so
		// that alone is only a doubt.
		random = random || c.digits > 0
		odd = odd || capitals || c.rises > 0
	}
	switch {
	case random:
		return likely
	case odd: // close by, one word that is not written like one is enough to doubt
		return possible
	}
	if random, _, mixed := scan(rest); random || mixed {
		return possible
	}
	return unlikely
}

// scan looks for random data. odd is a word with a capital inside or with
// letters and digits, and mixed one like a password: longer, and with both.
func scan(text []byte) (random, odd, mixed bool) {
	var word, all changes
	var recent [stretch]change // of the last characters of data, whatever is between them
	at := 0
	for _, b := range text {
		if classOf(b) == none {
			word = changes{}
			continue
		}
		word.add(b)
		// A name in code changes too, so a short word has to do it more often.
		if word.length >= 16 && word.rises > 0 && word.digits > 0 && word.rises+word.digits >= 4+word.length/8 {
			return true, true, true
		}
		odd = odd || word.rises+word.digits > 0
		mixed = mixed || word.length >= 8 && word.rises > 0 && word.digits > 0

		c := all.add(b)
		all.drop(recent[at])
		recent[at] = c
		at = (at + 1) % stretch
		// Random data has about 10 and 16. In trials with thousands of texts and
		// sources, fewer than one in a hundred had this many in some place.
		if all.length >= stretch && all.rises >= 6 && all.digits >= 7 && all.rises+all.digits >= 22 {
			return true, true, true
		}
	}
	return false, odd, mixed
}

type class byte

const (
	none class = iota
	small
	capital
	digit // or a plus sign, which is as rare within a word
	slash // is part of paths, so it counts for nothing
)

func classOf(b byte) class {
	switch {
	case b >= 'a' && b <= 'z':
		return small
	case b >= 'A' && b <= 'Z':
		return capital
	case b >= '0' && b <= '9' || b == '+':
		return digit
	case b == '/':
		return slash
	}
	return none
}

type change byte

const (
	same   change = iota
	rise          // from a small letter to a capital
	fall          // from a capital to a small letter, as in every name
	digits        // between a letter and a digit
)

// changes counts the changes in a row of characters.
type changes struct {
	length, rises, falls, digits int
	last                         class
}

func (c *changes) add(b byte) change {
	from, to := c.last, classOf(b)
	c.length++
	c.last = to
	switch {
	case from == small && to == capital:
		c.rises++
		return rise
	case from == capital && to == small:
		c.falls++
		return fall
	case from == digit && (to == small || to == capital), to == digit && (from == small || from == capital):
		c.digits++
		return digits
	}
	return same
}

// drop takes back what add returned.
func (c *changes) drop(old change) {
	switch old {
	case rise:
		c.rises--
	case fall:
		c.falls--
	case digits:
		c.digits--
	}
}
