import test from "node:test";
import assert from "node:assert/strict";

const { githubFailureMessage } = await import("../src/lib/auth-errors.ts");

test("githubFailureMessage: tanpa error tidak ada pesan", () => {
  assert.equal(githubFailureMessage(undefined), null);
  assert.equal(githubFailureMessage(""), null);
  assert.equal(githubFailureMessage(["github_cancelled"]), null);
});

test("githubFailureMessage: kode dikenal mendapat pesannya sendiri", () => {
  assert.match(
    githubFailureMessage("pendaftaran akun publik dimatikan"),
    /belum terdaftar/,
  );
  assert.match(githubFailureMessage("github_cancelled"), /dibatalkan/);
});

test("githubFailureMessage: teks dari alamat tidak pernah dipantulkan", () => {
  const evil = "<script>alert(1)</script>";
  const msg = githubFailureMessage(evil);
  assert.ok(!msg.includes(evil));
  assert.match(msg, /gagal/);
  // Nama properti bawaan objek bukan kode yang dikenal.
  assert.match(githubFailureMessage("constructor"), /gagal/);
});
