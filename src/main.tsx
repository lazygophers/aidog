import React from "react";
import ReactDOM from "react-dom/client";
import { createBrowserRouter, RouterProvider } from "react-router";
import App from "./App";
import { AppProvider } from "./context/AppContext";
import "./locales";
import "@fontsource-variable/geist";
import "@fontsource-variable/bricolage-grotesque";
import "@fontsource-variable/geist-mono";
import "./styles/globals.css";
import { installFrontendLog } from "./utils/frontendLog";
import { ErrorBoundary } from "./components/shared/ErrorBoundary";
import { routerBasename } from "./utils/navPath";

installFrontendLog();

// routeSync 的 useBlocker 要求 data router（BrowserRouter 不行，真机白屏过）；
// AppProvider 必须包在 RouterProvider 外（见 App.test.tsx::renderApp 注释）。
const router = createBrowserRouter([{ path: "*", element: <App /> }], {
  basename: routerBasename(),
});

ReactDOM.createRoot(document.getElementById("root") as HTMLElement).render(
  <React.StrictMode>
    <ErrorBoundary scope="root">
      <AppProvider>
        <RouterProvider router={router} />
      </AppProvider>
    </ErrorBoundary>
  </React.StrictMode>,
);
