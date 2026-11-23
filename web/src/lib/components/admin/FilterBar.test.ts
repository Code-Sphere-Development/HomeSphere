// @vitest-environment happy-dom
import { expect, test } from "vitest";
import { createRawSnippet } from "svelte";
import { fireEvent, render, screen } from "@testing-library/svelte";
import { locale } from "$lib/i18n";
import FilterBar from "./FilterBar.svelte";

test("the filter button points at its panel (aria-controls) only while the panel is there", async () => {
  locale.set("de");
  const children = createRawSnippet(() => ({
    render: () => "<label>Raum <input /></label>",
  }));
  render(FilterBar, { children, onreset: () => {}, id: "devs" });
  const button = screen.getByRole("button", { name: "Filter" });
  expect(button.getAttribute("aria-expanded")).toBe("false");
  expect(button.hasAttribute("aria-controls")).toBe(false);
  await fireEvent.click(button);
  expect(button.getAttribute("aria-controls")).toBe("devs-panel");
  expect(document.getElementById("devs-panel")).toBeTruthy();
  await fireEvent.click(button);
  expect(button.hasAttribute("aria-controls")).toBe(false);
});
