export interface NestoryDesktopBridge {
  isDesktop: true;
  platform: "macos" | "windows" | "linux";
  openDir: (target: "data" | "backups") => Promise<void>;
  notify: (title: string, body: string) => Promise<void>;
}

declare global {
  interface Window {
    __NESTORY_DESKTOP__?: NestoryDesktopBridge;
  }
}

export function getDesktopBridge(): NestoryDesktopBridge | undefined {
  if (typeof window === "undefined") return undefined;
  const bridge = window.__NESTORY_DESKTOP__;
  return bridge && bridge.isDesktop === true ? bridge : undefined;
}

export function isDesktopBridgeAvailable(): boolean {
  return Boolean(getDesktopBridge());
}

export function isMacDesktop(): boolean {
  const bridge = getDesktopBridge();
  if (bridge) return bridge.platform === "macos";
  if (typeof document !== "undefined") {
    return document.documentElement.dataset.desktopPlatform === "macos";
  }
  return false;
}

export function isApplePlatform(): boolean {
  const bridge = getDesktopBridge();
  if (bridge) return bridge.platform === "macos";
  if (typeof navigator === "undefined") return false;
  const nav = navigator as Navigator & { userAgentData?: { platform?: string } };
  const platform = nav.userAgentData?.platform ?? navigator.platform ?? navigator.userAgent ?? "";
  return /mac|iphone|ipad|ipod/i.test(platform);
}
