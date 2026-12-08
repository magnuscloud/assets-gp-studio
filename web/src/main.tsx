import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import App from "./App";
import ServerStatus from "./ServerStatus";
import "@fontsource/space-grotesk/latin-700.css"; // wordmark font, bundled (OFL), no network
import "./styles.css";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
    <ServerStatus />
  </StrictMode>,
);
