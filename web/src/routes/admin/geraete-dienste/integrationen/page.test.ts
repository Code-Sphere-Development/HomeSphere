// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/svelte";
import { locale } from "$lib/i18n";
import Integrationen from "./+page.svelte";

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
