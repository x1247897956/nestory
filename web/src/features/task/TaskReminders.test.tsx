import { render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { DateTime } from "luxon";
import { TaskReminders } from "./TaskReminders";

function renderReminders() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const router = createMemoryRouter([{ path: "*", element: <TaskReminders /> }]);
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  delete window.__NESTORY_DESKTOP__;
});

afterEach(() => {
  delete window.__NESTORY_DESKTOP__;
});

it("queries /workspace?from= and uses desktop native notify for task and upcoming event reminders", async () => {
  const notify = vi.fn().mockRejectedValueOnce(new Error("permission denied")).mockResolvedValue(undefined);
  window.__NESTORY_DESKTOP__ = {
    isDesktop: true,
    platform: "macos",
    openDir: vi.fn().mockResolvedValue(undefined),
    notify,
  };

  const now = DateTime.local();
  const dueDate = now.minus({ minutes: 1 }).toFormat("yyyy-MM-dd'T'HH:mm");
  const eventStart = now.plus({ minutes: 8 }).toISO()!;
  const eventEnd = now.plus({ minutes: 68 }).toISO()!;

  const fetchMock = vi.fn().mockResolvedValue(
    new Response(
      JSON.stringify({
        timezone: now.zoneName,
        tasks: [
          {
            id: "task-1",
            title: "Finalize Release Notes",
            project_id: "proj-1",
            project_title: "Nestory",
            due_date: dueDate,
            reminder: "at_time",
          },
        ],
        events: [
          {
            id: "evt-1",
            title: "Design Sync",
            project_id: "proj-1",
            project_title: "Nestory",
            start_at: eventStart,
            end_at: eventEnd,
          },
        ],
      }),
      { status: 200 },
    ),
  );
  vi.stubGlobal("fetch", fetchMock);

  renderReminders();

  await waitFor(() => {
    expect(screen.getByText("Finalize Release Notes")).toBeVisible();
    expect(screen.getByText("Design Sync")).toBeVisible();
  });

  // Verify /workspace?from= endpoint is preserved
  expect(fetchMock).toHaveBeenCalledWith(
    expect.stringMatching(/^\/api\/v1\/workspace\?from=.*&to=/),
    expect.any(Object),
  );

  // Desktop native notify called for both task and event, even when first promise rejects
  expect(notify).toHaveBeenCalledTimes(2);
  expect(notify).toHaveBeenCalledWith("任务提醒", expect.stringContaining("Finalize Release Notes"));
  expect(notify).toHaveBeenCalledWith("日程提醒", expect.stringContaining("Design Sync"));

  // Event toast links to the event route
  expect(screen.getByRole("link", { name: /查看日程/ })).toHaveAttribute(
    "href",
    "/projects/proj-1/events/evt-1",
  );
});

it("falls back to browser Notification API when desktop bridge is absent", async () => {
  const BrowserNotification = vi.fn();
  Object.defineProperty(BrowserNotification, "permission", { value: "granted" });
  vi.stubGlobal("Notification", BrowserNotification);

  const now = DateTime.local();
  const eventStart = now.plus({ minutes: 5 }).toISO()!;
  const eventEnd = now.plus({ minutes: 35 }).toISO()!;

  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify({
          timezone: now.zoneName,
          tasks: [],
          events: [
            {
              id: "evt-2",
              title: "Standup",
              project_id: "proj-2",
              project_title: "Core",
              start_at: eventStart,
              end_at: eventEnd,
              reminder: "15m",
            },
          ],
        }),
        { status: 200 },
      ),
    ),
  );

  renderReminders();

  await waitFor(() => expect(screen.getByText("Standup")).toBeVisible());
  expect(BrowserNotification).toHaveBeenCalledWith(
    "日程提醒",
    expect.objectContaining({ body: expect.stringContaining("Standup") }),
  );
});
