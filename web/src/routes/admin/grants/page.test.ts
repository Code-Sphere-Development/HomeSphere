// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { locale } from "$lib/i18n";
import Page from "./+page.svelte";

const json = (body: unknown) =>
  new Response(JSON.stringify(body), {
    headers: { "Content-Type": "application/json" },
  });
const routes: Record<string, unknown> = {
  "/api/v1/admin/users": { users: [] },
  "/api/v1/admin/roles": { roles: [] },
  "/api/v1/admin/areas": {
    areas: [{ id: "k", name: "Küche", position: 0, floor_id: "eg" }],
    floors: [{ id: "eg", name: "Erdgeschoss", level: 0, icon: "" }],
  },
  "/api/v1/admin/devices": { devices: [] },
};

beforeEach(() => {
  locale.set("de");
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) =>
      json(
        url.startsWith("/api/v1/admin/grants")
          ? { grants: [] }
          : (routes[url] ?? {}),
      ),
    ),
  );
});
afterEach(() => vi.unstubAllGlobals());

test("the chip of a room filter names the room with its floor", async () => {
  render(Page);
  await fireEvent.click(await screen.findByRole("button", { name: "Filter" }));
  const select = screen.getByLabelText("Ziel") as HTMLSelectElement;
  await waitFor(() =>
    expect([...select.options].some((o) => o.value === "k")).toBe(true),
  );
  const orig = select.querySelector.bind(select);
  select.querySelector = ((q: string) =>
    q === ":checked"
      ? [...select.options].find((o) => o.value === "k")
      : orig(q)) as typeof select.querySelector;
  await fireEvent.change(select, { target: { value: "k" } });
  expect(
    await screen.findByRole("button", {
      name: /Ziel: Raum: Küche \(Erdgeschoss\)/,
    }),
  ).toBeTruthy();
});
