// Signupdate makes the files the app's update check reads, beside the installer:
//
//	signupdate -keygen                            the signing key, once; prints its public half
//	signupdate -version 0.9.0 -changelog FILE SETUP
//	                                              latest.json and latest.json.sig
//
// The private key is ~/.config/tfparser/update-signing-key. Whoever has it can publish updates;
// without it, installed copies can never be updated again. It's never printed.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"topfrag.org/tfparser/core/internal/update"
)

func main() {
	log.SetFlags(0)
	keygen := flag.Bool("keygen", false, "make the signing key")
	version := flag.String("version", "", "the installer's version")
	changelog := flag.String("changelog", "", "CHANGELOG.md; the version must be its first")
	flag.Parse()
	config, err := os.UserConfigDir()
	check(err)
	path := filepath.Join(config, "tfparser", "update-signing-key")

	if *keygen {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		check(err)
		check(os.MkdirAll(filepath.Dir(path), 0o700))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // never over an existing one
		check(err)
		_, err = f.WriteString(base64.StdEncoding.EncodeToString(priv.Seed()) + "\n")
		check(err)
		check(f.Close())
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		return
	}

	data, err := os.ReadFile(path)
	check(err)
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(seed) != ed25519.SeedSize {
		log.Fatal("the signing key can't be read")
	}
	setup, err := os.ReadFile(flag.Arg(0))
	check(err)
	sum := sha256.Sum256(setup)
	m := update.Manifest{App: update.AppID, Version: *version, File: filepath.Base(flag.Arg(0)), Size: int64(len(setup)), SHA256: hex.EncodeToString(sum[:])}
	text, err := os.ReadFile(*changelog)
	check(err)
	m.Changes = update.ParseChangelog(string(text))
	if len(m.Changes) == 0 || m.Changes[0].Version != *version || m.Changes[0].Text == "" {
		log.Fatalf("CHANGELOG.md doesn't start with what's new in %s", *version)
	}
	m.Changes = m.Changes[:min(len(m.Changes), 20)]
	out, err := json.MarshalIndent(m, "", "  ")
	check(err)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.NewKeyFromSeed(seed), out))
	_, err = update.Verify(out, sig, update.Key) // as the app will
	check(err)
	dir := filepath.Dir(flag.Arg(0))
	check(os.WriteFile(filepath.Join(dir, update.ManifestName), out, 0o644))
	check(os.WriteFile(filepath.Join(dir, update.SignatureName), []byte(sig+"\n"), 0o644))
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
