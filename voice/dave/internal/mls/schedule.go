package mls

type epochSecrets struct {
	joiner        []byte
	welcome       []byte
	exporter      []byte
	authenticator []byte
	confirmation  []byte
	membership    []byte
	init          []byte
}

func joinerSecret(init, commit, context []byte) []byte {
	return expandWithLabel(extract(init, commit), "joiner", context, SecretSize)
}

func welcomeSecret(joiner []byte) (member, welcome []byte) {
	member = extract(joiner, make([]byte, SecretSize))
	return member, deriveSecret(member, "welcome")
}

func newEpoch(joiner, context []byte) epochSecrets {
	member, welcome := welcomeSecret(joiner)
	epoch := expandWithLabel(member, "epoch", context, SecretSize)
	return epochSecrets{
		joiner:        joiner,
		welcome:       welcome,
		exporter:      deriveSecret(epoch, "exporter"),
		authenticator: deriveSecret(epoch, "authentication"),
		confirmation:  deriveSecret(epoch, "confirm"),
		membership:    deriveSecret(epoch, "membership"),
		init:          deriveSecret(epoch, "init"),
	}
}
