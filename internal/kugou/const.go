package kugou

// Constants mirrored from MakcRe/KuGouMusicApi's lite (Kugou Concept Edition)
// platform configuration (util/config.json and util/request.js).
const (
	LiteAppID       = 3116
	LiteClientVer   = 11440
	SrcAppID        = 2919
	APIVersion      = 20
	DefaultBaseURL  = "https://gateway.kugou.com"
	DefaultUserAgent = "Android15-1070-11083-46-0-DiscoveryDRADProtocol-wifi"
	PlatformName    = "lite"
)

const (
	// Android request signature salt for the Concept Edition (lite) client.
	liteSalt = "LnT6xpN3khm36zse0QzvmgTZ3waWdRSA"
	// Web request signature salt.
	webSalt = "NVPh5oo715z5DIWAeQlhMDsWXXQV4hwt"
	// signKey salt for the Concept Edition.
	liteSignKeySalt = "185672dd44712f60bb1736df5a377e82"
	// Cloudlist appkey for the Concept Edition.
	liteAppKey = "LnT6xpN3khm36zse0QzvmgTZ3waWdRSA"
)

// LitePublicKeyPEM is the RSA public key used by the Concept Edition client
// for the pk/p fields (publicLiteRasKey in util/crypto.js).
const LitePublicKeyPEM = `-----BEGIN PUBLIC KEY-----
MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDECi0Np2UR87scwrvTr72L6oO01rBbbBPriSDFPxr3Z5syug0O24QyQO8bg27+0+4kBzTBTBOZ/WWU0WryL1JSXRTXLgFVxtzIY41Pe7lPOgsfTCn5kZcvKhYKJesKnnJDNr5/abvTGf+rHG3YRwsCHcQ08/q6ifSioBszvb3QiwIDAQAB
-----END PUBLIC KEY-----`

// Fixed AES key/iv pairs used by the Concept Edition login endpoints.
const (
	liteCellphoneT2Key   = "fd14b35e3f81af3817a20ae7adae7020"
	liteCellphoneT2IV    = "17a20ae7adae7020"
	liteCellphoneT1Key   = "5e4ef500e9597fe004bd09a46d8add98"
	liteCellphoneT1IV    = "04bd09a46d8add98"
	liteLoginTokenKey    = "c24f74ca2820225badc01946dba4fdf7"
	liteLoginTokenIV     = "adc01946dba4fdf7"
	liteTokenParamsKey   = "fd14b35e3f81af3817a20ae7adae7020"
	liteTokenParamsIV    = "17a20ae7adae7020"
	liteTokenT1Key       = "5e4ef500e9597fe004bd09a46d8add98"
	liteTokenT1IV        = "04bd09a46d8add98"
)
