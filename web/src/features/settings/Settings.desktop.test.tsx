import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { SettingsPage, type AutoBackupsResponse, type DesktopConnection } from "./Settings";
import { resetPreferences } from "./preferences";

const sampleBackups: AutoBackupsResponse = {
  enabled: true,
  keep_count: 7,
  backups_dir: "/Users/test/Library/Application Support/Nestory/backups",
  items: [
    {
      name: "nestory-auto-20261229-090000.zip",
      size: 204800,
      created_at: Date.UTC(2026, 11, 29, 1, 0, 0),
    },
  ],
};

const sampleConnection: DesktopConnection = {
  mode: "local",
  data_dir: "/Users/test/Library/Application Support/Nestory",
  backups_dir: "/Users/test/Library/Application Support/Nestory/backups",
  remote_url: "https://remote.nestory.example",
  has_token: true,
};

function renderSettings(opts?: {
  desktop?: boolean;
  backups?: AutoBackupsResponse;
  connection?: DesktopConnection;
}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData(["config"], {
    timezone: "Asia/Shanghai",
    version: "v1.0.0",
    desktop: opts?.desktop ?? false,
  });
  if (opts?.backups) {
    client.setQueryData(["backups"], opts.backups);
  }
  if (opts?.connection) {
    client.setQueryData(["desktop-connection"], opts.connection);
  }
  return {
    client,
    ...render(
      <QueryClientProvider client={client}>
        <SettingsPage />
      </QueryClientProvider>,
    ),
  };
}

beforeEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  resetPreferences();
  delete window.__NESTORY_DESKTOP__;
});

afterEach(() => {
  resetPreferences();
  delete window.__NESTORY_DESKTOP__;
});

it("manages auto-backup settings, runs snapshots, lists snapshots, and opens backup folder on desktop", async () => {
  const openDir = vi.fn().mockResolvedValue(undefined);
  window.__NESTORY_DESKTOP__ = {
    isDesktop: true,
    platform: "macos",
    openDir,
    notify: vi.fn().mockResolvedValue(undefined),
  };

  const fetchMock = vi.fn().mockImplementation((url: string, init?: RequestInit) => {
    if (url === "/api/v1/backups/settings" && init?.method === "PUT") {
      const body = JSON.parse(String(init.body ?? "{}"));
      return Promise.resolve(
        new Response(JSON.stringify({ ...sampleBackups, ...body }), { status: 200 }),
      );
    }
    if (url === "/api/v1/backups/run" && init?.method === "POST") {
      return Promise.resolve(
        new Response(
          JSON.stringify({
            ...sampleBackups,
            items: [
              {
                name: "nestory-auto-20261229-194500.zip",
                size: 307200,
                created_at: Date.UTC(2026, 11, 29, 11, 45, 0),
              },
              ...sampleBackups.items,
            ],
          }),
          { status: 201 },
        ),
      );
    }
    return Promise.resolve(new Response(JSON.stringify(sampleBackups), { status: 200 }));
  });
  vi.stubGlobal("fetch", fetchMock);

  renderSettings({ desktop: true, backups: sampleBackups });
  fireEvent.click(screen.getByRole("button", { name: "数据与维护" }));

  // Existing snapshot list renders with size
  expect(screen.getByText("nestory-auto-20261229-090000.zip")).toBeVisible();
  expect(screen.getByText("200.0 KB")).toBeVisible();

  // Update keep_count and save
  fireEvent.change(screen.getByRole("spinbutton", { name: /保留份数/ }), { target: { value: "14" } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(screen.getByText("自动备份设置已保存。")).toBeVisible());
  expect(fetchMock).toHaveBeenCalledWith(
    "/api/v1/backups/settings",
    expect.objectContaining({
      method: "PUT",
      body: JSON.stringify({ enabled: true, keep_count: 14 }),
    }),
  );

  // Trigger manual snapshot
  fireEvent.click(screen.getByRole("button", { name: "立即创建快照" }));
  await waitFor(() => expect(screen.getByText("快照备份已创建。")).toBeVisible());
  expect(screen.getByText("nestory-auto-20261229-194500.zip")).toBeVisible();

  // Desktop openDir("backups")
  fireEvent.click(screen.getByRole("button", { name: "打开备份文件夹" }));
  await waitFor(() => expect(openDir).toHaveBeenCalledWith("backups"));
});

it("hides desktop connection section on web when desktop is false and bridge is absent", () => {
  renderSettings({ desktop: false });
  expect(screen.queryByRole("button", { name: "桌面连接" })).not.toBeInTheDocument();
});

it("shows desktop connection mode when desktop: true, tests remote connection, saves and clears query cache, and opens data dir", async () => {
  const openDir = vi.fn().mockResolvedValue(undefined);
  window.__NESTORY_DESKTOP__ = {
    isDesktop: true,
    platform: "macos",
    openDir,
    notify: vi.fn().mockResolvedValue(undefined),
  };

  const fetchMock = vi.fn().mockImplementation((url: string, init?: RequestInit) => {
    if (url === "/api/v1/desktop/connection/test" && init?.method === "POST") {
      return Promise.resolve(
        new Response(JSON.stringify({ ok: true, version: "v1.4.2" }), { status: 200 }),
      );
    }
    if (url === "/api/v1/desktop/connection" && init?.method === "PUT") {
      const body = JSON.parse(String(init.body ?? "{}"));
      return Promise.resolve(
        new Response(
          JSON.stringify({
            ...sampleConnection,
            mode: body.mode,
            remote_url: body.remote_url ?? sampleConnection.remote_url,
            has_token: body.clear_token ? false : true,
          }),
          { status: 200 },
        ),
      );
    }
    if (url === "/api/v1/config") {
      return Promise.resolve(
        new Response(JSON.stringify({ timezone: "Asia/Shanghai", version: "v1.4.2", desktop: true }), {
          status: 200,
        }),
      );
    }
    return Promise.resolve(new Response(JSON.stringify(sampleConnection), { status: 200 }));
  });
  vi.stubGlobal("fetch", fetchMock);

  const { client } = renderSettings({ desktop: true, connection: sampleConnection });
  const clearSpy = vi.spyOn(client, "clear");

  fireEvent.click(screen.getByRole("button", { name: "桌面连接" }));
  expect(screen.getByRole("heading", { level: 1, name: "桌面连接" })).toBeVisible();
  expect(screen.getByText(sampleConnection.data_dir)).toBeVisible();

  // Open data directory
  fireEvent.click(screen.getByRole("button", { name: "打开数据文件夹" }));
  await waitFor(() => expect(openDir).toHaveBeenCalledWith("data"));

  // Switch to remote mode
  fireEvent.change(screen.getByLabelText(/连接模式/), { target: { value: "remote" } });
  expect(screen.getByLabelText(/访问密钥/)).toHaveAttribute("placeholder", "已保存密钥");

  // Test connection displays remote version
  fireEvent.click(screen.getByRole("button", { name: "测试连接" }));
  await waitFor(() => expect(screen.getByText("连接成功，远程版本：v1.4.2")).toBeVisible());

  // Clear saved token and save
  fireEvent.click(screen.getByRole("button", { name: "清除密钥" }));
  fireEvent.click(screen.getByRole("button", { name: "保存并切换" }));
  await waitFor(() => expect(screen.getByText("连接模式已保存，工作空间数据将重新加载。")).toBeVisible());

  expect(fetchMock).toHaveBeenCalledWith(
    "/api/v1/desktop/connection",
    expect.objectContaining({
      method: "PUT",
      body: JSON.stringify({
        mode: "remote",
        remote_url: "https://remote.nestory.example",
        clear_token: true,
      }),
    }),
  );
  expect(clearSpy).toHaveBeenCalled();
});

it("sends clear_token when testing connection after clearing saved token, and handles cancel-clear or entering a new token", async () => {
  const testBodies: Record<string, unknown>[] = [];
  const fetchMock = vi.fn().mockImplementation((url: string, init?: RequestInit) => {
    if (url === "/api/v1/desktop/connection/test" && init?.method === "POST") {
      const body = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
      testBodies.push(body);
      if (body.clear_token === true) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              error: { code: "unauthorized", message: "远程服务器需要有效的访问密钥" },
            }),
            { status: 401, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      return Promise.resolve(
        new Response(JSON.stringify({ ok: true, version: "v1.4.2" }), { status: 200 }),
      );
    }
    return Promise.resolve(new Response(JSON.stringify(sampleConnection), { status: 200 }));
  });
  vi.stubGlobal("fetch", fetchMock);

  renderSettings({
    desktop: true,
    connection: { ...sampleConnection, mode: "remote", has_token: true },
  });

  fireEvent.click(screen.getByRole("button", { name: "桌面连接" }));

  // Initial successful test before clearing token
  fireEvent.click(screen.getByRole("button", { name: "测试连接" }));
  await waitFor(() => expect(screen.getByText("连接成功，远程版本：v1.4.2")).toBeVisible());
  expect(testBodies[0]).toEqual({ remote_url: "https://remote.nestory.example" });

  // Click Clear token: stale test status should be cleared immediately
  fireEvent.click(screen.getByRole("button", { name: "清除密钥" }));
  expect(screen.queryByText("连接成功，远程版本：v1.4.2")).not.toBeInTheDocument();

  // Test connection before saving: must send clear_token: true without token and show 401 error
  fireEvent.click(screen.getByRole("button", { name: "测试连接" }));
  await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("远程服务器需要有效的访问密钥"));
  expect(testBodies[1]).toEqual({
    remote_url: "https://remote.nestory.example",
    clear_token: true,
  });
  expect(testBodies[1]).not.toHaveProperty("token");

  // Click Cancel clear: stale error should be cleared, and testing again must omit clear_token
  fireEvent.click(screen.getByRole("button", { name: "取消清除" }));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "测试连接" }));
  await waitFor(() => expect(screen.getByText("连接成功，远程版本：v1.4.2")).toBeVisible());
  expect(testBodies[2]).toEqual({ remote_url: "https://remote.nestory.example" });
  expect(testBodies[2]).not.toHaveProperty("clear_token");

  // Click Clear token, then type a new token: must send token without clear_token
  fireEvent.click(screen.getByRole("button", { name: "清除密钥" }));
  expect(screen.queryByText("连接成功，远程版本：v1.4.2")).not.toBeInTheDocument();
  fireEvent.change(screen.getByLabelText(/访问密钥/), { target: { value: "  new-secret-token  " } });
  fireEvent.click(screen.getByRole("button", { name: "测试连接" }));
  await waitFor(() => expect(screen.getByText("连接成功，远程版本：v1.4.2")).toBeVisible());
  expect(testBodies[3]).toEqual({
    remote_url: "https://remote.nestory.example",
    token: "new-secret-token",
  });
  expect(testBodies[3]).not.toHaveProperty("clear_token");
});
