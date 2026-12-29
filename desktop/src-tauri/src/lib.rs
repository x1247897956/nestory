use std::fs;
use std::io::{BufRead, BufReader, Read, Write};
use std::net::TcpStream;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::{mpsc, Mutex};
use std::thread;
use std::time::Duration;

use serde::Deserialize;
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem, Submenu};
use tauri::{AppHandle, Manager, RunEvent, WebviewWindowBuilder};
use url::Url;

const READY_PREFIX: &str = "NESTORY_DESKTOP_READY ";
const MENU_OPEN_SETTINGS_ID: &str = "open_settings";

struct GatewayState {
    child: Mutex<Option<Child>>,
    base_url: Mutex<Option<String>>,
}

impl Default for GatewayState {
    fn default() -> Self {
        Self {
            child: Mutex::new(None),
            base_url: Mutex::new(None),
        }
    }
}

impl GatewayState {
    fn set_child(&self, child: Child) {
        if let Ok(mut guard) = self.child.lock() {
            if let Some(mut old) = guard.take() {
                let _ = old.kill();
                let _ = old.wait();
            }
            *guard = Some(child);
        }
    }

    fn set_base_url(&self, url: String) {
        if let Ok(mut guard) = self.base_url.lock() {
            *guard = Some(url);
        }
    }

    fn get_base_url(&self) -> Option<String> {
        self.base_url.lock().ok().and_then(|g| g.clone())
    }

    fn kill_sidecar(&self) {
        if let Ok(mut guard) = self.child.lock() {
            if let Some(mut child) = guard.take() {
                let _ = child.kill();
                let _ = child.wait();
            }
        }
    }
}

impl Drop for GatewayState {
    fn drop(&mut self) {
        self.kill_sidecar();
    }
}

#[derive(Deserialize)]
struct ConnectionInfo {
    data_dir: String,
    backups_dir: String,
}

fn desktop_platform() -> &'static str {
    if cfg!(target_os = "macos") {
        "macos"
    } else if cfg!(target_os = "windows") {
        "windows"
    } else {
        "linux"
    }
}

fn build_init_script() -> String {
    let platform = desktop_platform();
    format!(
        r#"(function () {{
  var platform = "{platform}";
  function markPlatform() {{
    if (document.documentElement) {{
      document.documentElement.dataset.desktopPlatform = platform;
    }}
  }}
  markPlatform();
  if (!document.documentElement) {{
    document.addEventListener("DOMContentLoaded", markPlatform, {{ once: true }});
  }}
  function invokeCommand(cmd, args) {{
    if (window.__TAURI__ && window.__TAURI__.core && typeof window.__TAURI__.core.invoke === "function") {{
      return window.__TAURI__.core.invoke(cmd, args);
    }}
    if (window.__TAURI_INTERNALS__ && typeof window.__TAURI_INTERNALS__.invoke === "function") {{
      return window.__TAURI_INTERNALS__.invoke(cmd, args);
    }}
    return Promise.reject(new Error("Tauri IPC bridge unavailable"));
  }}
  if (!window.__NESTORY_DESKTOP__) {{
    Object.defineProperty(window, "__NESTORY_DESKTOP__", {{
      value: Object.freeze({{
        isDesktop: true,
        platform: platform,
        openDir: function (target) {{
          return invokeCommand("desktop_open_dir", {{ target: String(target || "") }});
        }},
        notify: function (title, body) {{
          return invokeCommand("desktop_notify", {{
            title: String(title == null ? "" : title),
            body: String(body == null ? "" : body),
          }});
        }},
      }}),
      configurable: false,
      writable: false,
    }});
  }}
}})();"#,
        platform = platform
    )
}

fn resolve_sidecar_binary() -> Result<PathBuf, String> {
    if let Ok(explicit) = std::env::var("NESTORY_SIDECAR_BIN") {
        let p = PathBuf::from(explicit.trim());
        if p.is_file() {
            return Ok(p);
        }
    }

    let triple = option_env!("NESTORY_TARGET_TRIPLE").unwrap_or("");
    let exe_suffix = if cfg!(target_os = "windows") { ".exe" } else { "" };
    let plain_name = format!("noteapp-desktop{exe_suffix}");
    let triple_name = if triple.is_empty() {
        String::new()
    } else {
        format!("noteapp-desktop-{triple}{exe_suffix}")
    };

    let mut candidates: Vec<PathBuf> = Vec::new();
    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            candidates.push(dir.join(&plain_name));
            if !triple_name.is_empty() {
                candidates.push(dir.join(&triple_name));
            }
            candidates.push(dir.join("binaries").join(&plain_name));
            if !triple_name.is_empty() {
                candidates.push(dir.join("binaries").join(&triple_name));
            }
        }
    }

    if let Ok(cwd) = std::env::current_dir() {
        for base in [
            cwd.join("desktop").join("src-tauri").join("binaries"),
            cwd.join("src-tauri").join("binaries"),
            cwd.join("binaries"),
        ] {
            if !triple_name.is_empty() {
                candidates.push(base.join(&triple_name));
            }
            candidates.push(base.join(&plain_name));
        }
    }

    for candidate in candidates {
        if candidate.is_file() {
            return Ok(candidate);
        }
    }

    Err(format!(
        "Unable to locate {plain_name} sidecar binary. Build it via scripts/build-desktop.sh or set NESTORY_SIDECAR_BIN."
    ))
}

fn spawn_gateway_and_navigate(app: AppHandle) {
    thread::spawn(move || {
        let bin = match resolve_sidecar_binary() {
            Ok(p) => p,
            Err(err) => {
                show_boot_error(&app, &err);
                return;
            }
        };

        let mut cmd = Command::new(&bin);
        cmd.stdout(Stdio::piped()).stderr(Stdio::inherit());
        #[cfg(target_os = "windows")]
        {
            use std::os::windows::process::CommandExt;
            const CREATE_NO_WINDOW: u32 = 0x0800_0000;
            cmd.creation_flags(CREATE_NO_WINDOW);
        }

        let mut child = match cmd.spawn() {
            Ok(c) => c,
            Err(err) => {
                show_boot_error(&app, &format!("Failed to start noteapp-desktop: {err}"));
                return;
            }
        };

        let stdout = match child.stdout.take() {
            Some(s) => s,
            None => {
                let _ = child.kill();
                let _ = child.wait();
                show_boot_error(&app, "Failed to capture sidecar stdout");
                return;
            }
        };

        app.state::<GatewayState>().set_child(child);

        let (tx, rx) = mpsc::channel::<Result<String, String>>();
        thread::spawn(move || {
            let reader = BufReader::new(stdout);
            let mut sent = false;
            for line in reader.lines() {
                match line {
                    Ok(text) => {
                        if !sent {
                            if let Some(rest) = text.trim().strip_prefix(READY_PREFIX) {
                                let _ = tx.send(Ok(rest.trim().to_string()));
                                sent = true;
                            }
                        }
                    }
                    Err(err) => {
                        if !sent {
                            let _ = tx.send(Err(format!("Failed reading sidecar output: {err}")));
                            sent = true;
                        }
                        break;
                    }
                }
            }
            if !sent {
                let _ = tx.send(Err(
                    "Sidecar exited before reporting NESTORY_DESKTOP_READY".to_string(),
                ));
            }
        });

        match rx.recv_timeout(Duration::from_secs(20)) {
            Ok(Ok(ready_url)) => {
                app.state::<GatewayState>().set_base_url(ready_url.clone());
                match Url::parse(&ready_url) {
                    Ok(parsed) => {
                        if let Some(window) = app.get_webview_window("main") {
                            if let Err(err) = window.navigate(parsed) {
                                show_boot_error(
                                    &app,
                                    &format!("Failed to open local gateway {ready_url}: {err}"),
                                );
                            }
                        }
                    }
                    Err(err) => {
                        show_boot_error(&app, &format!("Invalid gateway URL {ready_url}: {err}"));
                    }
                }
            }
            Ok(Err(err)) => show_boot_error(&app, &err),
            Err(_) => show_boot_error(&app, "Timed out waiting for local Nestory gateway startup"),
        }
    });
}

fn show_boot_error(app: &AppHandle, message: &str) {
    eprintln!("Nestory desktop boot error: {message}");
    if let Some(window) = app.get_webview_window("main") {
        if let Ok(encoded) = serde_json::to_string(message) {
            let js = format!(
                "var el = document.getElementById('boot-status'); if (el) {{ el.textContent = {encoded}; }}"
            );
            let _ = window.eval(&js);
        }
    }
}

fn query_gateway_connection(base_url: &str) -> Option<ConnectionInfo> {
    let parsed = Url::parse(base_url).ok()?;
    let host = parsed.host_str()?;
    let port = parsed.port_or_known_default()?;
    let addr = format!("{host}:{port}");

    let mut stream = TcpStream::connect(&addr).ok()?;
    let _ = stream.set_read_timeout(Some(Duration::from_secs(3)));
    let _ = stream.set_write_timeout(Some(Duration::from_secs(3)));

    let request = format!(
        "GET /api/v1/desktop/connection HTTP/1.0\r\nHost: {addr}\r\nAccept: application/json\r\nConnection: close\r\n\r\n"
    );
    stream.write_all(request.as_bytes()).ok()?;

    let mut raw = Vec::new();
    stream.read_to_end(&mut raw).ok()?;
    let response = String::from_utf8(raw).ok()?;
    let (headers, body) = response.split_once("\r\n\r\n")?;
    if !headers.starts_with("HTTP/1.1 200") && !headers.starts_with("HTTP/1.0 200") {
        return None;
    }
    serde_json::from_str::<ConnectionInfo>(body.trim()).ok()
}

fn default_nestory_data_dir() -> Result<PathBuf, String> {
    #[cfg(target_os = "macos")]
    {
        let home = std::env::var_os("HOME").ok_or("HOME environment variable is not set")?;
        Ok(PathBuf::from(home)
            .join("Library")
            .join("Application Support")
            .join("Nestory"))
    }
    #[cfg(target_os = "windows")]
    {
        let appdata =
            std::env::var_os("APPDATA").ok_or("APPDATA environment variable is not set")?;
        Ok(PathBuf::from(appdata).join("Nestory"))
    }
    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        if let Some(xdg) = std::env::var_os("XDG_CONFIG_HOME") {
            if !xdg.is_empty() {
                return Ok(PathBuf::from(xdg).join("Nestory"));
            }
        }
        let home = std::env::var_os("HOME").ok_or("HOME environment variable is not set")?;
        Ok(PathBuf::from(home).join(".config").join("Nestory"))
    }
}

fn open_path_in_file_manager(dir: &Path) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    let mut cmd = {
        let mut c = Command::new("open");
        c.arg(dir);
        c
    };

    #[cfg(target_os = "windows")]
    let mut cmd = {
        let mut c = Command::new("explorer");
        c.arg(dir);
        c
    };

    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    let mut cmd = {
        let mut c = Command::new("xdg-open");
        c.arg(dir);
        c
    };

    cmd.spawn()
        .map(|_| ())
        .map_err(|err| format!("Failed to open directory {}: {err}", dir.display()))
}

#[tauri::command]
fn desktop_open_dir(target: String, state: tauri::State<'_, GatewayState>) -> Result<(), String> {
    let target = target.trim();
    if target != "data" && target != "backups" {
        return Err(format!("Unsupported directory target: {target}"));
    }

    let dir_path = if let Some(base_url) = state.get_base_url() {
        if let Some(info) = query_gateway_connection(&base_url) {
            if target == "backups" {
                PathBuf::from(info.backups_dir)
            } else {
                PathBuf::from(info.data_dir)
            }
        } else {
            let base = default_nestory_data_dir()?;
            if target == "backups" {
                base.join("backups")
            } else {
                base
            }
        }
    } else {
        let base = default_nestory_data_dir()?;
        if target == "backups" {
            base.join("backups")
        } else {
            base
        }
    };

    fs::create_dir_all(&dir_path)
        .map_err(|err| format!("Failed to create directory {}: {err}", dir_path.display()))?;
    open_path_in_file_manager(&dir_path)
}

#[tauri::command]
fn desktop_notify(title: String, body: String) -> Result<(), String> {
    let title = if title.trim().is_empty() {
        "Nestory".to_string()
    } else {
        title
    };

    #[cfg(target_os = "macos")]
    {
        // Pass title & body via argv to avoid AppleScript injection.
        let script =
            "on run argv\ndisplay notification (item 2 of argv) with title (item 1 of argv)\nend run";
        Command::new("osascript")
            .arg("-e")
            .arg(script)
            .arg("--")
            .arg(&title)
            .arg(&body)
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
            .map(|_| ())
            .map_err(|err| format!("Failed to trigger macOS notification: {err}"))
    }

    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        let ps = r#"Add-Type -AssemblyName System.Windows.Forms; $n = New-Object System.Windows.Forms.NotifyIcon; $n.Icon = [System.Drawing.SystemIcons]::Information; $n.BalloonTipTitle = $env:NESTORY_NOTIFY_TITLE; $n.BalloonTipText = $env:NESTORY_NOTIFY_BODY; $n.Visible = $true; $n.ShowBalloonTip(5000); Start-Sleep -Seconds 6; $n.Dispose()"#;
        let _ = Command::new("powershell")
            .args(["-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", ps])
            .env("NESTORY_NOTIFY_TITLE", &title)
            .env("NESTORY_NOTIFY_BODY", &body)
            .creation_flags(CREATE_NO_WINDOW)
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn();
        Ok(())
    }

    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        let _ = Command::new("notify-send")
            .arg("--")
            .arg(&title)
            .arg(&body)
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn();
        Ok(())
    }
}

fn build_app_menu(app: &AppHandle) -> tauri::Result<Menu<tauri::Wry>> {
    let settings_item = MenuItem::with_id(
        app,
        MENU_OPEN_SETTINGS_ID,
        "Settings…",
        true,
        Some("CmdOrCtrl+,"),
    )?;

    let app_submenu = Submenu::with_items(
        app,
        "Nestory",
        true,
        &[
            &PredefinedMenuItem::about(app, Some("About Nestory"), None)?,
            &PredefinedMenuItem::separator(app)?,
            &settings_item,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::services(app, None)?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::hide(app, None)?,
            &PredefinedMenuItem::hide_others(app, None)?,
            &PredefinedMenuItem::show_all(app, None)?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::quit(app, None)?,
        ],
    )?;

    let edit_submenu = Submenu::with_items(
        app,
        "Edit",
        true,
        &[
            &PredefinedMenuItem::undo(app, None)?,
            &PredefinedMenuItem::redo(app, None)?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::cut(app, None)?,
            &PredefinedMenuItem::copy(app, None)?,
            &PredefinedMenuItem::paste(app, None)?,
            &PredefinedMenuItem::select_all(app, None)?,
        ],
    )?;

    let window_submenu = Submenu::with_items(
        app,
        "Window",
        true,
        &[
            &PredefinedMenuItem::minimize(app, None)?,
            &PredefinedMenuItem::maximize(app, None)?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::close_window(app, None)?,
        ],
    )?;

    Menu::with_items(app, &[&app_submenu, &edit_submenu, &window_submenu])
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let app = tauri::Builder::default()
        .manage(GatewayState::default())
        .invoke_handler(tauri::generate_handler![desktop_open_dir, desktop_notify])
        .setup(|app| {
            let menu = build_app_menu(app.handle())?;
            app.set_menu(menu)?;

            app.on_menu_event(|app_handle, event| {
                if event.id() == MENU_OPEN_SETTINGS_ID {
                    if let Some(window) = app_handle.get_webview_window("main") {
                        let _ = window.eval(
                            "if (window.location.pathname !== '/settings') { window.location.assign('/settings'); }",
                        );
                    }
                }
            });

            let init_script = build_init_script();
            if let Some(window_cfg) = app.config().app.windows.first() {
                WebviewWindowBuilder::from_config(app.handle(), window_cfg)?
                    .initialization_script(&init_script)
                    .build()?;
            } else {
                WebviewWindowBuilder::new(app, "main", tauri::WebviewUrl::default())
                    .title("Nestory")
                    .inner_size(1280.0, 840.0)
                    .min_inner_size(960.0, 640.0)
                    .initialization_script(&init_script)
                    .build()?;
            }

            spawn_gateway_and_navigate(app.handle().clone());
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("error while building Nestory desktop application");

    app.run(|app_handle, event| {
        if let RunEvent::Exit = event {
            app_handle.state::<GatewayState>().kill_sidecar();
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn init_script_exposes_contract_1_bridge() {
        let script = build_init_script();
        assert!(script.contains("dataset.desktopPlatform"));
        assert!(script.contains("__NESTORY_DESKTOP__"));
        assert!(script.contains("isDesktop: true"));
        assert!(script.contains("desktop_open_dir"));
        assert!(script.contains("desktop_notify"));
    }

    #[test]
    fn default_data_dir_ends_with_nestory() {
        let dir = default_nestory_data_dir().expect("default data dir");
        assert_eq!(dir.file_name().and_then(|s| s.to_str()), Some("Nestory"));
    }
}
