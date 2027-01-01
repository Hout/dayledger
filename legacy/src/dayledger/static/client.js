// The API token and requests to the server.

import { byId } from "./dom.js";

const TOKEN_KEY = "dayledger.token";

let token = sessionStorage.getItem(TOKEN_KEY) || "";

export function takeToken(text) {
  const marker = "#token=";
  const found = text.includes(marker)
    ? text.slice(text.indexOf(marker) + marker.length)
    : text;
  token = found.trim();
  sessionStorage.setItem(TOKEN_KEY, token);
}

export function takeTokenFromAddress() {
  if (!location.hash.startsWith("#token=")) return false;
  takeToken(location.hash);
  history.replaceState(null, "", location.pathname);
  return true;
}

class ApiError extends Error {
  constructor(message, status) {
    super(message);
    this.status = status;
  }
}

export async function send(path, options = {}) {
  let response;
  try {
    const headers = { Authorization: `Bearer ${token}` };
    if (options.data) headers["Content-Type"] = "application/json";
    response = await fetch(`/api/v1${path}`, {
      method: options.method || "GET",
      headers,
      body: options.data ? JSON.stringify(options.data) : undefined,
    });
  } catch {
    throw new ApiError("Cannot reach the server. Is journal serve running?", 0);
  }
  if (response.status === 401) {
    byId("auth").hidden = false;
    throw new ApiError("The token was not accepted.", 401);
  }
  if (!response.ok) {
    const body = await response.json().catch(() => null);
    throw new ApiError(
      body?.error?.message || `Request failed (${response.status})`,
      response.status,
    );
  }
  return response;
}

export const api = async (path, options) => (await send(path, options)).json();
