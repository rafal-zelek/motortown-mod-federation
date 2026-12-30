import { createApp } from "vue";
import { httpApi, type ModsApi } from "./api";
import App from "./App.vue";
import { detectLang, type Lang } from "./i18n";
import { openRequest, parseFragment } from "./request";
import { createModsStore } from "./store";
import "./theme.css";
import "./mods.css";

/** Options of the Go package modsui that the page needs. */
type Config = {
  app: string;
  /** Path that Back leads to, or empty. */
  home: string;
  language: Lang | "";
  theme: Record<string, string>;
  repositories: string[];
};

const { token, request } = parseFragment(location.hash);
// A reloaded page must not start the same operation again.
if (request) history.replaceState(null, "", "#" + token);

function show(api: ModsApi, config: Config, token: string) {
  for (const [name, value] of Object.entries(config.theme))
    document.documentElement.style.setProperty(name, value);
  const lang = config.language || detectLang(navigator.languages);
  const store = createModsStore(api, lang, {
    app: config.app,
    home: config.home && config.home + "#" + token,
    repositories: config.repositories,
  });
  document.documentElement.lang = lang;
  document.title = `${store.t("mods.title")} · ${config.app}`;
  createApp(App, { store }).mount("#app");
  return store;
}

async function start() {
  const query = new URLSearchParams(location.search);
  // The mock is left out of release builds: `?mock=<scenario>` in `npm run dev`,
  // or VITE_MODS_MOCK=1 to bake it into a build.
  if (
    import.meta.env.VITE_MODS_MOCK === "1" ||
    (import.meta.env.DEV && query.has("mock"))
  ) {
    const { scenarioMock } = await import("./mock/scenarios");
    const { mock, play } = scenarioMock(query.get("mock") ?? "");
    const config: Config = {
      app: query.get("app") ?? "Mod Federation",
      home: "/",
      language: query.get("lang") === "pl" ? "pl" : "en",
      theme: {},
      repositories: ["rafal-zelek/motortown-companion"],
    };
    const store = show(mock, config, "");
    Object.assign(window, { mtMock: mock });
    return play(store);
  }
  const baseUrl = new URL(".", location.href).href.replace(/\/$/, "");
  const response = await fetch(baseUrl + "/config.json");
  if (!response.ok) throw new Error(`config.json: ${response.status}`);
  const config: Config = await response.json();
  const store = show(httpApi({ baseUrl, token }), config, token);
  // The saved list first: the check may wait for GitHub.
  await store.refresh();
  setInterval(() => void store.refresh(), 2000);
  store.openMods();
  openRequest(store, request);
}
void start();
