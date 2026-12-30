import assert from "node:assert/strict";
import { test } from "node:test";
import { httpApi } from "./api.ts";
import { blockerButtons, blockerTextKeys } from "./flow.ts";
import { ownHomepage } from "./homepage.ts";
import { openRequest, parseFragment } from "./request.ts";
import type { ModsStore } from "./store.ts";

test("the blockers table: buttons, the highlighted one last", () => {
  const table = {
    gameRunning: "cancel recheck*",
    foreignLoader: "cancel folder recheck*",
    unknownBuild: "anyway cancel*",
    alsoInstalls: "cancel all*",
    offline: "cancel retry*",
    downloadFailed: "cancel retry*",
    attestationMissing: "github close*",
    attestationInvalid: "github close*",
    catalogMismatch: "github close*",
    releaseReplaced: "github close*",
    flagged: "anyway cancel*",
    unscanned: "anyway cancel*",
    interrupted: "close repair*",
  } as const;
  for (const [kind, expected] of Object.entries(table))
    assert.equal(
      blockerButtons(kind as keyof typeof table)
        .map((b) => b.id + (b.primary ? "*" : ""))
        .join(" "),
      expected,
      kind,
    );
  assert.equal(blockerButtons("gameRunning", false).at(-1)?.id, "continue");
});

test("the texts follow what is known about the blocker", () => {
  const unknown = { kind: "unknownBuild", build: "", digest: "x" } as const;
  assert.deepEqual(
    blockerTextKeys({ ...unknown, testedBuilds: ["0.7.21-B1194"] }),
    ["bl.build.h", "bl.build.p"],
  );
  assert.deepEqual(blockerTextKeys({ ...unknown, testedBuilds: [] }), [
    "bl.build.h",
    "bl.build.untested",
  ]);
  const list = { kind: "alsoInstalls", digest: "x", packages: [] } as const;
  assert.deepEqual(blockerTextKeys({ ...list, packages: [] }), [
    "bl.also.h",
    "bl.also.p",
  ]);
  assert.deepEqual(blockerTextKeys({ kind: "downloadFailed" }), [
    "bl.download.h",
    "bl.download.p",
  ]);
  assert.deepEqual(blockerTextKeys({ kind: "downloadFailed", missing: true }), [
    "bl.missing.h",
    "bl.missing.p",
  ]);
});

test("a homepage only under the same owner on github.com", () => {
  const repo = "example-garage/motortown-mods";
  assert.equal(
    ownHomepage("https://github.com/Example-Garage/other", repo),
    "https://github.com/Example-Garage/other",
  );
  for (const url of [
    undefined,
    "not a url",
    "http://github.com/example-garage/x",
    "https://github.com/example-garage-evil/x",
    "https://github.com/example-garage/../someone/x",
    "https://github.com.evil.test/example-garage/x",
    "https://user@github.com/example-garage/x",
    "https://evil.test/github.com/example-garage/x",
    "javascript:alert(1)",
  ])
    assert.equal(ownHomepage(url, repo), "", String(url));
});

test("requests carry the token and go to the folder of the page", async () => {
  const seen: [string, RequestInit][] = [];
  const api = httpApi(
    { baseUrl: "http://127.0.0.1:4100/mods", token: "secret" },
    async (url, init) => {
      seen.push([String(url), init!]);
      return new Response(JSON.stringify({ error: "notFound" }), {
        status: 422,
      });
    },
  );
  await assert.rejects(api.addRepository("github.com/a/b"), {
    code: "notFound",
    status: 422,
  });
  assert.equal(seen[0][0], "http://127.0.0.1:4100/mods/api/mods/repos");
  assert.deepEqual(seen[0][1].headers, {
    "X-Mods-Token": "secret",
    "Content-Type": "application/json",
  });
  // An image path must not be able to take the token anywhere else.
  await assert.rejects(api.image("//evil.test/x.png"), {
    code: "badImagePath",
  });
  assert.equal(seen.length, 1);
});

test("the address holds the token and what a link asks for", () => {
  assert.deepEqual(parseFragment("#abc"), { token: "abc" });
  assert.deepEqual(parseFragment("#abc&install=rafal.gps"), {
    token: "abc",
    request: { action: "install", id: "rafal.gps" },
  });
  assert.deepEqual(parseFragment("#abc&repair=Motor%20Town").request, {
    action: "repair",
    id: "Motor Town",
  });
  for (const rest of ["&remove=x", "&install=", "&install", "&%zz=%zz", "&"])
    assert.deepEqual(parseFragment("#abc" + rest), { token: "abc" }, rest);
});

test("a link acts like a click, and never over an open operation", () => {
  const calls: string[] = [];
  const store = (operationId: string | null) =>
    ({
      state: { dialog: null, overview: { operationId } },
      find: (id: string) => (id === "a.b" ? { id } : undefined),
      openPage: (id: string) => calls.push("page " + id),
      run: (action: string, id: string) => calls.push(action + " " + id),
    }) as unknown as ModsStore;
  openRequest(store(null));
  openRequest(store(null), { action: "install", id: "un.known" });
  openRequest(store("7"), { action: "install", id: "a.b" });
  assert.deepEqual(calls, []);
  openRequest(store(null), { action: "install", id: "a.b" });
  openRequest(store(null), { action: "mod", id: "a.b" });
  assert.deepEqual(calls, ["install a.b", "page a.b"]);
});

test("no screen builds HTML from strings", async () => {
  const { readdir, readFile } = await import("node:fs/promises");
  const directory = new URL(".", import.meta.url);
  for (const name of await readdir(directory, { recursive: true }))
    if (/\.(vue|ts)$/.test(name) && !name.endsWith(".test.ts"))
      assert.doesNotMatch(
        await readFile(new URL(name, directory), "utf8"),
        /v-html=|innerHTML|insertAdjacentHTML|outerHTML/,
        name,
      );
});
