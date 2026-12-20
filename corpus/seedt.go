// SeedT, in a file of its own so the hash it is taken from can cover
// corpus/familyr.go without covering itself.
package corpus

// SeedT is the first 8 bytes of internal/claims SeedHash, the SHA-256 of the
// code that decides family T's numbers (the models in reader/ and models/,
// the generator corpus/familyr.go, the comparison corpus/replay.go and the
// second environment oracle/run/wire), when T was generated and recorded.
// internal/claims TestFamilyTSeed fails when that code changes, so T is
// always files no change to it can have looked at: a change gives a new
// seed, new files, and a new recording.
const SeedT = 0x9c444d8340225891
