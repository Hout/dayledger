// Reloads the view when the journal changes, by holding a request open.

import { api } from "./client.js";

const RETRY_MS = 3000;

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// A hidden tab holds no request: the browser allows only a few per server.
function visible() {
  if (!document.hidden) return Promise.resolve();
  return new Promise((resolve) =>
    document.addEventListener("visibilitychange", () => resolve(visible()), {
      once: true,
    }),
  );
}

// Calls reload once at the start and again after every change.
export async function follow(reload) {
  let since = "";
  let loaded = false;
  for (;;) {
    try {
      const { stamp } = await api(
        `/changes?since=${encodeURIComponent(since)}`,
      );
      if (stamp !== since || !loaded) {
        since = stamp;
        loaded = true;
        await reload();
      }
    } catch (error) {
      // Without a first load, reload reports what is wrong.
      if (!loaded) await reload();
      loaded = true;
      // A refused token needs a new one, which reloads the page.
      if (error.status === 401) return;
      await pause(RETRY_MS);
    }
    await visible();
  }
}
