// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/svelte";
import { locale } from "$lib/i18n";
import Integrationen from "./+page.svelte";

vi.mock("$app/state", () => ({ page: { url: new URL("http://x/admin/geraete-dienste/integrationen") } }));

afterEach(() => vi.unstubAllGlobals());

test('the Integrationen tab has the main button "Gerät hinzufügen", which opens the dialog', async () => {
  locale.set("de");
  vi.stubGlobal(
    "fetch",
    vi.fn(
      async () =>
        new Response(JSON.stringify({ options: [] }), {
          headers: { "Content-Type": "application/json" },
        }),
    ),
  );
  render(Integrationen);
  expect(screen.queryByRole("dialog")).toBeNull();
  await fireEvent.click(
    screen.getByRole("button", { name: "Gerät hinzufügen" }),
  );
  expect(screen.getByRole("dialog", { name: "Gerät hinzufügen" })).toBeTruthy();
  await fireEvent.click(
    screen.getAllByRole("button", { name: "Schließen" }).at(-1)!,
  );
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("an integration opens the list of its devices, not its settings", async () => {
  locale.set("de");
  const { app } = await import("$lib/stores/app");
  app.update((a) => ({
    ...a,
    plugins: [
      { plugin_id: "tuya", name: { de: "Tuya" }, pages: [], actions: [] },
      {
        plugin_id: "wakeonlan",
        name: { de: "Wake on LAN" },
        pages: [{ id: "wakeonlan", title: { de: "Wake on LAN" }, icon: "mdi:power", element: "x", script: "y", min: "admin" } as never],
        actions: [],
      },
    ],
  }));
  render(Integrationen);
  const tuya = screen.getByRole("link", { name: /Tuya/ });
  expect(tuya.getAttribute("href")).toBe("/admin/devices?plugin=tuya");
  expect(screen.getByRole("link", { name: /Wake on LAN/ }).getAttribute("href")).toBe("/admin/devices?plugin=wakeonlan");
  // Tiles sorted by name; the search narrows them (umlauts and case ignored).
  const grid = () => screen.queryByRole("list", { name: "Integrationen" });
  const names = () => [...(grid()?.querySelectorAll("a") ?? [])].map((l) => l.textContent?.trim());
  expect(names()).toEqual(["HomeSphere App", "Tuya", "Wake on LAN"]);
  expect((screen.getByRole("searchbox", { name: "Suche" }) as HTMLInputElement).placeholder).toBe("Integrationen suchen");
  await fireEvent.input(screen.getByRole("searchbox"), { target: { value: "wake" } });
  expect(names()).toEqual(["Wake on LAN"]);
  await fireEvent.input(screen.getByRole("searchbox"), { target: { value: "xyz" } });
  expect(grid()).toBeNull();
  expect(screen.getByRole("status").textContent).toContain("xyz");
  app.update((a) => ({ ...a, plugins: [] }));
});

test("the HomeSphere app is a tile like a plugin, without a plugin behind it", async () => {
  locale.set("de");
  const { app } = await import("$lib/stores/app");
  app.update((a) => ({ ...a, plugins: [] }));
  render(Integrationen);
  const tile = screen.getByRole("link", { name: /HomeSphere App/ });
  expect(tile.getAttribute("href")).toBe("/admin/devices?plugin=mobile_app");
  await fireEvent.input(screen.getByRole("searchbox"), { target: { value: "homesphere" } });
  expect(screen.getByRole("link", { name: /HomeSphere App/ })).toBeTruthy();
});
