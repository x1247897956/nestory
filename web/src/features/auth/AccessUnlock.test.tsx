import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { AccessGate } from "./AccessUnlock";
import { api } from "../../app/api";

function renderGate(client?: QueryClient) {
  const qc = client ?? new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return {
    qc,
    ...render(
      <QueryClientProvider client={qc}>
        <AccessGate>
          <div>app-unlocked-content</div>
        </AccessGate>
      </QueryClientProvider>,
    ),
  };
}

beforeEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  delete window.__NESTORY_DESKTOP__;
  delete document.documentElement.dataset.desktopPlatform;
});

afterEach(() => {
  delete window.__NESTORY_DESKTOP__;
  delete document.documentElement.dataset.desktopPlatform;
});

it("shows unlock screen when auth is required, displays invalid token error, and unlocks on valid token", async () => {
  const fetchMock = vi.fn().mockImplementation((url: string, init?: RequestInit) => {
    if (url === "/api/v1/auth/status") {
      return Promise.resolve(
        new Response(JSON.stringify({ required: true, authenticated: false }), { status: 200 }),
      );
    }
    if (url === "/api/v1/auth/session" && init?.method === "POST") {
      const body = JSON.parse(String(init.body ?? "{}"));
      if (body.token === "secret-123") {
        return Promise.resolve(new Response(JSON.stringify({ authenticated: true }), { status: 200 }));
      }
      return Promise.resolve(
        new Response(JSON.stringify({ error: { code: "unauthorized", message: "访问密钥无效" } }), {
          status: 401,
        }),
      );
    }
    return Promise.resolve(new Response(JSON.stringify({}), { status: 200 }));
  });
  vi.stubGlobal("fetch", fetchMock);

  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const clearSpy = vi.spyOn(qc, "clear");
  renderGate(qc);

  await waitFor(() => expect(screen.getByRole("heading", { name: "解锁 Nestory" })).toBeVisible());
  expect(screen.queryByText("app-unlocked-content")).not.toBeInTheDocument();

  // Wrong token shows 401 error
  fireEvent.change(screen.getByLabelText("访问密钥"), { target: { value: "wrong-token" } });
  fireEvent.click(screen.getByRole("button", { name: "解锁工作空间" }));
  await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("访问密钥无效"));

  // Valid token unlocks and clears queries
  fireEvent.change(screen.getByLabelText("访问密钥"), { target: { value: "secret-123" } });
  fireEvent.click(screen.getByRole("button", { name: "解锁工作空间" }));
  await waitFor(() => expect(screen.getByText("app-unlocked-content")).toBeVisible());
  expect(clearSpy).toHaveBeenCalled();
});

it("locks the app when a subsequent API call returns 401", async () => {
  let authed = true;
  const fetchMock = vi.fn().mockImplementation((url: string) => {
    if (url === "/api/v1/auth/status") {
      return Promise.resolve(
        new Response(JSON.stringify({ required: true, authenticated: authed }), { status: 200 }),
      );
    }
    if (url === "/api/v1/projects") {
      return Promise.resolve(
        new Response(JSON.stringify({ error: { code: "unauthorized", message: "需要访问密钥" } }), {
          status: 401,
        }),
      );
    }
    return Promise.resolve(new Response(JSON.stringify({}), { status: 200 }));
  });
  vi.stubGlobal("fetch", fetchMock);

  renderGate();
  expect(screen.getByText("app-unlocked-content")).toBeVisible();

  authed = false;
  await expect(api("/projects")).rejects.toMatchObject({ status: 401 });
  await waitFor(() => expect(screen.getByRole("heading", { name: "解锁 Nestory" })).toBeVisible());
});

it("offers desktop fallback to switch back to local mode when locked", async () => {
  window.__NESTORY_DESKTOP__ = {
    isDesktop: true,
    platform: "macos",
    openDir: vi.fn().mockResolvedValue(undefined),
    notify: vi.fn().mockResolvedValue(undefined),
  };

  const fetchMock = vi.fn().mockImplementation((url: string, init?: RequestInit) => {
    if (url === "/api/v1/auth/status") {
      return Promise.resolve(
        new Response(JSON.stringify({ required: true, authenticated: false }), { status: 200 }),
      );
    }
    if (url === "/api/v1/desktop/connection" && init?.method === "PUT") {
      return Promise.resolve(
        new Response(
          JSON.stringify({
            mode: "local",
            data_dir: "/Users/test/Nestory",
            backups_dir: "/Users/test/Nestory/backups",
            remote_url: "",
            has_token: false,
          }),
          { status: 200 },
        ),
      );
    }
    return Promise.resolve(new Response(JSON.stringify({}), { status: 200 }));
  });
  vi.stubGlobal("fetch", fetchMock);

  renderGate();
  await waitFor(() => expect(screen.getByRole("button", { name: "切换到本机离线模式" })).toBeVisible());

  fireEvent.click(screen.getByRole("button", { name: "切换到本机离线模式" }));
  await waitFor(() => expect(screen.getByText("app-unlocked-content")).toBeVisible());
  expect(fetchMock).toHaveBeenCalledWith(
    "/api/v1/desktop/connection",
    expect.objectContaining({
      method: "PUT",
      body: JSON.stringify({ mode: "local" }),
    }),
  );
});

it("stays unlocked when /auth/status fails or returns 404 for backward compatibility", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("Not Found", { status: 404 })));
  renderGate();
  await waitFor(() => expect(screen.getByText("app-unlocked-content")).toBeVisible());
  expect(screen.queryByRole("heading", { name: "解锁 Nestory" })).not.toBeInTheDocument();
});
