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
import { loadUiState } from "./utils/uiState";

installFrontendLog();

// routeSync 的 useBlocker 要求 data router（BrowserRouter 不行，真机白屏过）；
// AppProvider 必须包在 RouterProvider 外（见 App.test.tsx::renderApp 注释）。
const router = createBrowserRouter([{ path: "*", element: <App /> }], {
  basename: routerBasename(),
});

const root = ReactDOM.createRoot(document.getElementById("root") as HTMLElement);

// 侧栏、记忆页等在首帧就要读到库里的值，读完再渲染（本机读库，超时照默认值渲染）。
void loadUiState().finally(() => root.render(
  <React.StrictMode>
    <ErrorBoundary scope="root">
      <AppProvider>
        <RouterProvider router={router} />
      </AppProvider>
    </ErrorBoundary>
  </React.StrictMode>,
));
