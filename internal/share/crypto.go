package share

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

const (
	wirePrefix = "stg1."
	maxWire    = 4000
)

type envelope struct {
	V     int    `json:"v"`
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
	MD    bool   `json:"md,omitempty"`
	Image string `json:"img,omitempty"`
}

func NewKey() ([]byte, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// Seal encrypts msg for topic. The key never goes into the result. AAD is the
// topic, so a ciphertext copied to another topic does not open.
func Seal(key []byte, topic string, msg Out) ([]byte, error) {
	env := envelope{V: 1, Title: msg.Title, MD: msg.Markdown}
	if msg.Attach != "" || !utf8.Valid(msg.Body) {
		env.Image = base64.StdEncoding.EncodeToString(msg.Body)
	} else {
		env.Body = string(msg.Body)
	}
	wire, err := sealEnv(key, topic, env)
	if err != nil {
		return nil, err
	}
	if len(wire) <= maxWire && env.Image == "" {
		return wire, nil
	}
	if env.Image != "" {
		env.Image = ""
		env.Body = "(image omitted; an encrypted ntfy message must fit in 4KB)\n"
		return sealEnv(key, topic, env)
	}
	body := []byte(env.Body)
	for len(wire) > maxWire && len(body) > 64 {
		body = trimUTF8Front(body[len(body)/2:])
		env.Body = "… truncated\n" + string(body)
		wire, err = sealEnv(key, topic, env)
		if err != nil {
			return nil, err
		}
	}
	if len(wire) > maxWire {
		return nil, fmt.Errorf("encrypted message is %d bytes, over the ntfy inline limit", len(wire))
	}
	return wire, nil
}

func Open(key []byte, topic string, wire []byte) (envelope, error) {
	var env envelope
	if len(wire) < len(wirePrefix) || string(wire[:len(wirePrefix)]) != wirePrefix {
		return env, fmt.Errorf("not an encrypted stage message")
	}
	raw, err := base64.RawURLEncoding.DecodeString(string(wire[len(wirePrefix):]))
	if err != nil {
		return env, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return env, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return env, err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return env, fmt.Errorf("ciphertext too short")
	}
	plain, err := gcm.Open(nil, raw[:ns], raw[ns:], []byte(topic))
	if err != nil {
		return env, err
	}
	if err := json.Unmarshal(plain, &env); err != nil {
		return env, err
	}
	return env, nil
}

func sealEnv(key []byte, topic string, env envelope) ([]byte, error) {
	plain, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nonce, nonce, plain, []byte(topic))
	out := make([]byte, len(wirePrefix)+base64.RawURLEncoding.EncodedLen(len(sealed)))
	copy(out, wirePrefix)
	base64.RawURLEncoding.Encode(out[len(wirePrefix):], sealed)
	return out, nil
}
