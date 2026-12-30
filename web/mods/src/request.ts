import type { ModsStore } from "./store.ts";

export type PageRequest = {
  action: "install" | "update" | "repair" | "mod";
  id: string;
};

/**
 * The fragment of the page's address: the token, and what a link of the host
 * asks for, such as "#<token>&install=<mod ID>". Only somebody who knows the
 * token can write such a link that works.
 */
export function parseFragment(fragment: string): {
  token: string;
  request?: PageRequest;
} {
  const [token, ...rest] = fragment.replace(/^#/, "").split("&");
  for (const [action, id] of new URLSearchParams(rest.join("&")))
    if (/^(install|update|repair|mod)$/.test(action) && id)
      return {
        token,
        request: { action: action as PageRequest["action"], id },
      };
  return { token };
}

/** Does what the link asked for, as if the player had clicked it here. */
export function openRequest(store: ModsStore, request?: PageRequest) {
  // An operation that is still open comes first.
  if (!request || store.state.dialog || store.state.overview?.operationId)
    return;
  if (!store.find(request.id)) return;
  if (request.action === "mod") store.openPage(request.id);
  else store.run(request.action, request.id);
}
