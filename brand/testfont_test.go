package brand

import "encoding/base64"

// testSans is Test Sans, a one-glyph WOFF2 font generated for the tests by
// make-test-font.py in vps-site-brands' contract/testdata. It sits here
// rather than in a testdata folder because the template's self-tests copy
// the app without its testdata folders.
var testSans, _ = base64.StdEncoding.DecodeString("d09GMgABAAAAAAEgAAoAAAAAAngAAADaAAEAAAAAAAAAAAAAAAAAAAAAAAAAAAAABmAANAocNgE2AiQDCAsGAAQgBWYHJhvXAUgehXHj0yhC1KzFLTQPjx3xvGOx97epXBGRox9iyCZBDFGM1ZC6lubUzW9t0ASLuoC2jzEogTIvhKid//XAbnAcUQAy0Lj4MqgswzIOOOEeY1dJeZY1PBd1nVntDDDAQwpPqroNFBqrFqzGhjGC55+6BAJQYBA09oABpJkiC5eNeSAIr5umOMJ9spED4CvPt6ZCoD+1oxUIvZHon1DYHwEAVP5iD4TSAgoAAOMmIBYElINFy1Agzk4Z5eiyptzy6uEb9QFgiwxGojdPbWCKJCYlTw9mbewK")

const testSansLicence = "Test Sans is a font with one glyph, generated for the tests only. It is\ndedicated to the public domain (CC0 1.0).\n"
