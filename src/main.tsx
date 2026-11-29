import React from "react";
import ReactDOM from "react-dom/client";
import { BrowserRouter } from "react-router";
import App from "./App";
import { AppProvider } from "./context/AppContext";
import "./locales";
import "./styles/globals.css";
import { installFrontendLog } from "./utils/frontendLog";
import { ErrorBoundary } from "./components/shared/ErrorBoundary";
import { routerBasename } from "./utils/navPath";

installFrontendLog();

ReactDOM.createRoot(document.getElementById("root") as HTMLElement).render(
  <React.StrictMode>
    <ErrorBoundary scope="root">
      <AppProvider>
        <BrowserRouter basename={routerBasename()}>
          <App />
        </BrowserRouter>
      </AppProvider>
    </ErrorBoundary>
  </React.StrictMode>,
);
