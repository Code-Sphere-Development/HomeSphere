// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/svelte";
import { locale } from "$lib/i18n";
import Page from "./+page.svelte";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
const invalid = () =>
  json({ error: { code: "invalid_input", message: "x" } }, 400);
const user = {
  id: "u1",
  username: "anna",
  display_name: "Anna",
  kind: "person",
  locale: "de",
  is_admin: false,
  disabled: false,
  locked_until: "2026-11-23T10:00:00Z",
  totp_enrolled: false,
  role_ids: [],
};

beforeEach(() => {
  locale.set("de");
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      if (method === "GET" && url === "/api/v1/admin/users")
        return json({ users: [user] });
      if (method === "GET" && url === "/api/v1/admin/roles")
        return json({ roles: [] });
      return invalid();
    }),
  );
});
afterEach(() => vi.unstubAllGlobals());

test("an invalid input reads as a username/password problem only in the user form, not for list actions", async () => {
  render(Page);
  const more = (await screen.findAllByRole("button", { name: /^Weitere Aktionen/ }))[0];
  await fireEvent.click(more);
  await fireEvent.click(await screen.findByRole("menuitem", { name: "Entsperren" }));
  await waitFor(() =>
    expect(screen.getByRole("alert").textContent).toBe(
      "Die Eingabe ist ungültig.",
    ),
  );

  await fireEvent.click(
    screen.getByRole("button", { name: "Benutzer anlegen" }),
  );
  const dialog = screen.getByRole("dialog");
  await fireEvent.input(within(dialog).getByLabelText("Benutzername"), {
    target: { value: "bob" },
  });
  await fireEvent.submit(dialog.querySelector("form")!);
  await waitFor(() =>
    expect(within(dialog).getByRole("alert").textContent).toMatch(
      /Benutzername und Passwort/,
    ),
  );
});
