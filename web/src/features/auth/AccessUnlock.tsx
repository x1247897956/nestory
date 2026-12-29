import { useCallback, useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, ApiError, onUnauthorized } from "../../app/api";
import { isDesktopBridgeAvailable, isMacDesktop } from "../../app/desktop";
import { t, translateError, useI18n } from "../../i18n";
import "./access-unlock.css";

export type AuthStatus = {
  required: boolean;
  authenticated: boolean;
};

export async function fetchAuthStatus(): Promise<AuthStatus> {
  try {
    const res = await fetch("/api/v1/auth/status");
    if (!res || !res.ok) {
      return { required: false, authenticated: true };
    }
    const data = await res.json();
    if (
      data &&
      typeof data === "object" &&
      (data as { required?: unknown }).required === true &&
      (data as { authenticated?: unknown }).authenticated === false
    ) {
      return { required: true, authenticated: false };
    }
    return { required: false, authenticated: true };
  } catch {
    return { required: false, authenticated: true };
  }
}

export function AccessUnlock({
  onUnlocked,
  desktopMode,
}: {
  onUnlocked: () => void;
  desktopMode?: boolean;
}) {
  useI18n();
  const queryClient = useQueryClient();
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [switchingLocal, setSwitchingLocal] = useState(false);
  const [error, setError] = useState("");
  const showDesktopFallback = desktopMode ?? (isDesktopBridgeAvailable() || isMacDesktop());

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || switchingLocal) return;
    const trimmed = token.trim();
    if (!trimmed) {
      setError("请输入访问密钥");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const res = await api<{ authenticated?: boolean }>("/auth/session", "POST", {
        token: trimmed,
      });
      if (res?.authenticated === false) {
        setError("访问密钥无效");
        return;
      }
      setToken("");
      queryClient.clear();
      void queryClient.invalidateQueries();
      onUnlocked();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        setError(err.message || "访问密钥无效");
      } else {
        setError((err as Error).message || "请求失败");
      }
    } finally {
      setBusy(false);
    }
  };

  const handleSwitchLocal = async () => {
    if (busy || switchingLocal) return;
    setSwitchingLocal(true);
    setError("");
    try {
      await api("/desktop/connection", "PUT", { mode: "local" });
      setToken("");
      queryClient.clear();
      void queryClient.invalidateQueries();
      onUnlocked();
    } catch (err) {
      setError((err as Error).message || "切换本机模式失败，请重试。");
    } finally {
      setSwitchingLocal(false);
    }
  };

  return (
    <div className="access-unlock-stage" role="main">
      <section className="access-unlock-card" aria-label={t("访问密钥验证")}>
        <div className="access-unlock-brand">
          <img src="/icon.svg" alt="" width="38" height="38" />
          <div>
            <h1>{t("解锁 Nestory")}</h1>
            <p>{t("此工作空间已启用访问密钥保护，请输入密钥以继续。")}</p>
          </div>
        </div>

        <form className="access-unlock-form" onSubmit={(e) => void handleSubmit(e)}>
          <label htmlFor="nestory-access-token">{t("访问密钥")}</label>
          <input
            id="nestory-access-token"
            type="password"
            autoComplete="current-password"
            autoFocus
            disabled={busy || switchingLocal}
            value={token}
            placeholder={t("请输入访问密钥")}
            onChange={(e) => {
              setToken(e.target.value);
              if (error) setError("");
            }}
          />
          {error && (
            <p role="alert" className="access-unlock-error">
              {translateError(error)}
            </p>
          )}
          <button
            type="submit"
            className="primary access-unlock-submit"
            disabled={busy || switchingLocal || !token.trim()}
          >
            {busy ? t("正在验证…") : t("解锁工作空间")}
          </button>
        </form>

        {showDesktopFallback && (
          <div className="access-unlock-desktop">
            <p>{t("远程连接密钥失效或暂时无法访问？")}</p>
            <button
              type="button"
              className="access-unlock-local-btn"
              disabled={busy || switchingLocal}
              onClick={() => void handleSwitchLocal()}
            >
              {switchingLocal ? t("正在切换…") : t("切换到本机离线模式")}
            </button>
          </div>
        )}
      </section>
    </div>
  );
}

export function AccessGate({
  children,
  desktopMode,
}: {
  children: ReactNode;
  desktopMode?: boolean;
}) {
  const [locked, setLocked] = useState(false);
  const mounted = useRef(true);
  const requestSeq = useRef(0);

  const checkStatus = useCallback(async () => {
    const seq = ++requestSeq.current;
    const status = await fetchAuthStatus();
    if (mounted.current && seq === requestSeq.current) {
      setLocked(status.required && !status.authenticated);
    }
  }, []);

  useEffect(() => {
    mounted.current = true;
    void checkStatus();
    const unsubscribe = onUnauthorized(() => {
      void checkStatus();
    });
    return () => {
      mounted.current = false;
      unsubscribe();
    };
  }, [checkStatus]);

  if (locked) {
    return (
      <AccessUnlock
        desktopMode={desktopMode}
        onUnlocked={() => setLocked(false)}
      />
    );
  }

  return <>{children}</>;
}
