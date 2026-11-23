// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/svelte";
import { locale } from "$lib/i18n";
import Page from "./+page.svelte";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
const grant = (
  id: string,
  role_id: string | null,
  user_id: string | null = null,
) => ({
  id,
  role_id,
  user_id,
  subject_name: "",
  target_kind: "all",
  target_id: "",
  level: "view",
  valid_from: null,
  valid_until: null,
});
let urls: string[];
let grantsFail: boolean;

beforeEach(() => {
  locale.set("de");
  urls = [];
  grantsFail = false;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      urls.push(url);
      if (url === "/api/v1/admin/roles")
        return json({
          roles: [
            { id: "r1", name: "Familie", require_2fa: false },
            { id: "r2", name: "Gäste", require_2fa: true },
          ],
        });
      if (url === "/api/v1/admin/grants")
        return grantsFail
          ? json({ error: { code: "internal", message: "x" } }, 500)
          : json({
              grants: [
                grant("g1", "r1"),
                grant("g2", "r1"),
                grant("g3", null, "u1"),
              ],
            });
      return json({}, 404);
    }),
  );
});
afterEach(() => vi.unstubAllGlobals());

const rightsOf = (name: string) =>
  screen.getByRole("link", { name }).closest("tr")!.querySelectorAll("td")[2]
    .textContent;

test("the number of rights per role comes from one list of all grants", async () => {
  render(Page);
  await screen.findByRole("link", { name: "Familie" });
  await waitFor(() => expect(rightsOf("Familie")).toBe("2"));
  expect(rightsOf("Gäste")).toBe("0");
  expect(urls.filter((u) => u.startsWith("/api/v1/admin/grants"))).toEqual([
    "/api/v1/admin/grants",
  ]);
});

test("without the grants the roles still show, the counts as unknown", async () => {
  grantsFail = true;
  render(Page);
  await screen.findByRole("link", { name: "Familie" });
  expect(rightsOf("Familie")).toBe("–");
  expect(screen.getByRole("alert").textContent).toMatch(
    /Zahl der Rechte je Rolle ist nicht verfügbar/,
  );
});
