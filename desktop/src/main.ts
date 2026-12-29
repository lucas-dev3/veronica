import "@fontsource-variable/inter";
import { mount } from "svelte";
import App from "./App.svelte";
import "./app.css";
import { prefs } from "./lib/prefs.svelte";
import { setTheme } from "./transport";

// Before the first paint, so the app never shows in the other theme.
void setTheme(prefs.theme);

mount(App, { target: document.getElementById("app")! });

// A file dropped where nothing takes it would be opened in place of the app.
// Registered first: whoever takes files says so after.
for (const type of ["dragover", "drop"] as const) {
  window.addEventListener(type, (e) => {
    if (!e.dataTransfer?.types.includes("Files")) return;
    if (type === "dragover") e.dataTransfer.dropEffect = "none";
    e.preventDefault();
  });
}
