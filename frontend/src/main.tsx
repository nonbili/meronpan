import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { installDesktopRuntime } from "./lib/wails";
import { App } from "./App";
import "./index.css";

installDesktopRuntime();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
