import assert from "node:assert/strict";
import { test } from "node:test";
import { ago, detectLang, translate } from "./i18n.ts";
import { strings } from "./strings.ts";

test("texts name the program and the numbers", () => {
  const params = { app: "Companion", n: 2 };
  assert.equal(
    translate("en", "tr.att.bad.p", params),
    "Companion won’t install it.",
  );
  assert.equal(translate("pl", "bl.vt.more", params), "i jeszcze 2");
});

test("Polish only when it is the first browser language", () => {
  assert.equal(detectLang(["pl-PL", "en"]), "pl");
  assert.equal(detectLang(["de-DE", "pl"]), "en");
  assert.equal(detectLang([]), "en");
});

test("every text exists in both languages with the same placeholders", () => {
  const holes = (value: unknown) =>
    [...new Set(JSON.stringify(value).match(/\{\w+\}/g) ?? [])].sort();
  for (const [key, { en, pl }] of Object.entries(strings)) {
    assert.ok(en && pl, key);
    assert.deepEqual(holes(en), holes(pl), key);
  }
});

test("how long ago", () => {
  const now = Date.parse("2026-12-30T12:00:00Z");
  assert.equal(ago("en", "2026-12-30T11:59:30Z", now), "just now");
  assert.equal(ago("en", "2026-12-30T11:55:00Z", now), "5 minutes ago");
  assert.equal(ago("pl", "2026-12-30T11:55:00Z", now), "5 minut temu");
  assert.equal(ago("en", "2026-12-28T12:00:00Z", now), "2 days ago");
});
