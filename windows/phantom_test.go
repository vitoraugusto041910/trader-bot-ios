package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
)

func TestBase58RoundTrip(t *testing.T) {
	raw := []byte{0, 1, 2, 250, 9, 8, 7}
	enc := base58Encode(raw)
	dec, err := base58Decode(enc)
	if err != nil {
		t.Fatal(err)
	}
	if string(dec) != string(raw) {
		t.Fatalf("base58 divergiu: %v", dec)
	}
}

func TestSignSolanaTransactionKeepsMessage(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	raw := append([]byte{1}, make([]byte, 64)...)
	raw = append(raw, msg...)
	signed, err := signSolanaTransaction(raw, key)
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(key.Public().(ed25519.PublicKey), msg, signed[1:65]) {
		t.Fatal("assinatura Solana inválida")
	}
}
