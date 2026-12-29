import {t, useI18n, translateError} from "../../i18n";
import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api, notifyUnauthorized } from '../../app/api';
import { getDesktopBridge, isDesktopBridgeAvailable } from '../../app/desktop';
import { defaultSettings, normalizeSettings, readSettings, resetPreferences, saveSettings, updateSettings, useSettings, useSettingsStorageError, type Settings } from './preferences';
import './settings.css';

type GroupId = 'general' | 'appearance' | 'calendar' | 'editor' | 'notifications' | 'data' | 'desktop' | 'about';

type NavItem = { id: GroupId; label: string; keywords: string };
type NavSection = { title: string; items: readonly NavItem[] };

const baseNavSections: readonly NavSection[] = [
 {
  title: '偏好设置',
  items: [
   { id: 'general', label: '通用', keywords: '语言 启动 language startup general' },
   { id: 'appearance', label: '外观', keywords: '主题 浅色 深色 字号 密度 theme dark light appearance font density' },
   { id: 'calendar', label: '日历与时间', keywords: '星期 时区 视图 时长 时间格式 calendar time timezone week' },
   { id: 'editor', label: '编辑器', keywords: '正文 宽度 拼写 字号 editor writing spell' },
   { id: 'notifications', label: '邮件通知', keywords: '邮件 通知 smtp email notification 提醒' },
  ],
 },
 {
  title: '工作空间管理',
  items: [
   { id: 'data', label: '数据与维护', keywords: '导出 恢复 备份 重置 迁移 data backup export import reset' },
   { id: 'desktop', label: '桌面连接', keywords: '桌面 本地 远程 服务器 离线 连接 desktop local remote server connection' },
   { id: 'about', label: '关于', keywords: '版本 许可 开源 about version license' },
  ],
 },
];

const groupDescriptions: Record<GroupId, string> = {
 general: '让 Nestory 更贴合你的工作习惯。',
 appearance: '调整界面主题、字号比例与布局呼吸感。',
 calendar: '统一配置日历起始日、时间格式与默认日程时长。',
 editor: '定制专注写作的正文字号、栏宽与拼写辅助。',
 notifications: '通过邮件接收任务到期和日程提醒。',
 data: '导出或恢复工作空间数据，以及管理自动备份与个人偏好。',
 desktop: '在本机离线存储与远程自部署 Nestory 服务器之间切换。',
 about: '让想法、行动和时间，在同一个项目里相遇。',
};

const repository = 'https://github.com/x1247897956/nestory';
const transferLimit = 512 * 1024 * 1024;

function GroupIcon({ id }: { id: GroupId }) {
 const props = { width: 16, height: 16, viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', strokeWidth: 1.7, strokeLinecap: 'round' as const, strokeLinejoin: 'round' as const, 'aria-hidden': true };
 switch (id) {
  case 'general':
   return <svg {...props}><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z"/></svg>;
  case 'appearance':
   return <svg {...props}><circle cx="13.5" cy="6.5" r=".5" fill="currentColor"/><circle cx="17.5" cy="10.5" r=".5" fill="currentColor"/><circle cx="8.5" cy="7.5" r=".5" fill="currentColor"/><circle cx="6.5" cy="12.5" r=".5" fill="currentColor"/><path d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10c.93 0 1.5-.7 1.5-1.5 0-.39-.15-.74-.39-1.01-.23-.26-.38-.61-.38-.99 0-.83.67-1.5 1.5-1.5H16c3.31 0 6-2.69 6-6 0-4.96-4.49-9-10-9Z"/></svg>;
  case 'calendar':
   return <svg {...props}><rect x="3" y="4" width="18" height="18" rx="2"/><path d="M16 2v4M8 2v4M3 10h18"/></svg>;
  case 'editor':
   return <svg {...props}><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>;
  case 'notifications':
   return <svg {...props}><rect x="3" y="5" width="18" height="14" rx="2"/><path d="m3 7 9 6 9-6"/></svg>;
  case 'data':
   return <svg {...props}><ellipse cx="12" cy="5" rx="9" ry="3"/><path d="M3 5v14a9 3 0 0 0 18 0V5"/><path d="M3 12a9 3 0 0 0 18 0"/></svg>;
  case 'desktop':
   return <svg {...props}><rect x="2" y="3" width="20" height="14" rx="2"/><path d="M8 21h8M12 17v4"/></svg>;
  case 'about':
   return <svg {...props}><circle cx="12" cy="12" r="10"/><path d="M12 16v-4M12 8h.01"/></svg>;
 }
}

function initialGroup(): GroupId {
 const raw = typeof window !== 'undefined' ? window.location.hash.replace(/^#settings-/, '') : '';
 if (raw === 'general' || raw === 'appearance' || raw === 'calendar' || raw === 'editor' || raw === 'notifications' || raw === 'data' || raw === 'desktop' || raw === 'about') return raw;
 return 'general';
}

function Row({title,description,htmlFor,children}:{title:string;description?:string;htmlFor?:string;children:ReactNode}) {
 useI18n();
 const copy = htmlFor ? (
  <label className="setting-copy" htmlFor={htmlFor}>
   <span className="setting-title">{t(title)}</span>
   {description && <span className="setting-description">{t(description)}</span>}
  </label>
 ) : (
  <div className="setting-copy">
   <span className="setting-title">{t(title)}</span>
   {description && <p>{t(description)}</p>}
  </div>
 );
 return <div className="setting-row">{copy}<div className="setting-control">{children}</div></div>;
}

function Choice<K extends keyof Settings>({name,setting,options}:{name:string;setting:K;options:readonly (readonly [Settings[K],string])[]}) {
 useI18n();
 const settings = useSettings();
 return <select aria-label={t(name)} value={String(settings[setting])} onChange={event => {
  const value = options.find(([value]) => String(value) === event.target.value)?.[0];
  if (value !== undefined) updateSettings({[setting]:value});
 }}>{options.map(([value,label]) => <option key={String(value)} value={String(value)}>{t(label)}</option>)}</select>;
}

function download(blob:Blob,name:string) {
 const url=URL.createObjectURL(blob);
 const link=document.createElement('a');link.href=url;link.download=name;document.body.append(link);link.click();link.remove();
 window.setTimeout(() => URL.revokeObjectURL(url),1000);
}

async function failure(response:Response):Promise<never> {
 let message='操作失败，请检查连接后重试。';
 try { const body=await response.json();if(body.error?.message)message=body.error.message; } catch { /* A proxy may return HTML. */ }
 throw new Error(message);
}

function WorkspaceTransfer() {
 useI18n();
 const client=useQueryClient();
 const [file,setFile]=useState<File>();
 const [busy,setBusy]=useState<'export'|'import'|null>(null);
 const [error,setError]=useState('');
 const [status,setStatus]=useState('');
 const input=useRef<HTMLInputElement>(null);
 useEffect(() => {
  if(!busy)return;
  const guard=(event:BeforeUnloadEvent) => {event.preventDefault();event.returnValue='';};
  window.addEventListener('beforeunload',guard);return () => window.removeEventListener('beforeunload',guard);
 },[busy]);
 const run=async(action:'export'|'import') => {
  if(busy || (action==='import' && !file))return;
  setBusy(action);setError('');setStatus('');
  try {
   const response=await fetch('/api/v1/transfer/'+action,{method:action==='export'?'GET':'POST',...(action==='import'?{body:file,headers:{'Content-Type':'application/zip'}}:{})});
   if(response.status===401)notifyUnauthorized();
   if(!response.ok)await failure(response);
   if(action==='export'){
    download(await response.blob(),`nestory-workspace-${new Date().toISOString().slice(0,10)}.zip`);
    setStatus('工作空间备份已下载，包含全部项目、正文、关联和附件。');
   }else{
    await client.invalidateQueries();setFile(undefined);if(input.current)input.current.value='';
    setStatus('工作空间已恢复，可以从侧栏打开项目。');
   }
  }catch(error){setError((error as Error).message);}finally{setBusy(null);}
 };
 return <div className="workspace-transfer" data-dirty={busy==='import'}>
  <div className="settings-card">
   <Row title="手动迁移工作空间" description="换电脑或迁移实例时，手动导出项目、笔记、任务、日程、自定义属性和附件，包含归档与回收站。日常误删请从回收站恢复。">
    <button disabled={!!busy} onClick={() => void run('export')}>{busy==='export'?t("正在生成备份…"):t("导出工作空间")}</button>
   </Row>
   <div className="setting-row restore-row"><div className="setting-copy"><span className="setting-title">{t("从备份恢复")}</span><p>{t("选择 Nestory 导出的 ZIP。仅可恢复到空工作空间，已有内容不会被覆盖。在线备份上限 512 MiB、10,000 个附件；更大的工作空间请使用部署备份。")}</p></div>
    <div className="restore-controls"><input ref={input} aria-label={t("工作空间备份文件")} type="file" accept=".zip,application/zip" disabled={!!busy} onChange={event => {
     const next=event.target.files?.[0];setError('');setStatus('');setFile(undefined);
     if(next && (next.size>transferLimit || !next.name.toLowerCase().endsWith('.zip'))){setError('请选择不超过 512 MiB 的 Nestory ZIP 备份。');event.target.value='';return;}setFile(next);
    }}/><button disabled={!file || !!busy} onClick={() => void run('import')}>{busy==='import'?t("正在校验并恢复…"):t("恢复工作空间")}</button></div>
   </div>
  </div>
  {busy && <p role="status" className="settings-feedback">{busy==='export'?t("正在打包数据和附件，请稍候。"):t("正在校验备份并恢复，请保持页面打开。")}</p>}
  {status && <p role="status" className="settings-feedback">{t(status)}</p>}
  {error && <p role="alert" className="settings-error">{translateError(error)}</p>}
 </div>;
}

export type AutoBackupItem = {
 name: string;
 size: number;
 created_at: number;
};

export type AutoBackupsResponse = {
 enabled: boolean;
 keep_count: number;
 backups_dir: string;
 items: AutoBackupItem[];
};

function formatFileSize(bytes: number): string {
 if (!Number.isFinite(bytes) || bytes < 0) return '0 B';
 if (bytes < 1024) return `${bytes} B`;
 if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
 if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
 return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

function AutoBackups() {
 const { language } = useI18n();
 const queryClient = useQueryClient();
 const desktop = getDesktopBridge();
 const backupsQuery = useQuery({
  queryKey: ['backups'],
  queryFn: () => api<AutoBackupsResponse>('/backups'),
 });
 const [enabled, setEnabled] = useState(false);
 const [keepCount, setKeepCount] = useState('7');
 const [saving, setSaving] = useState(false);
 const [running, setRunning] = useState(false);
 const [status, setStatus] = useState('');
 const [error, setError] = useState('');

 useEffect(() => {
  if (!backupsQuery.data) return;
  setEnabled(!!backupsQuery.data.enabled);
  setKeepCount(String(backupsQuery.data.keep_count || 7));
 }, [backupsQuery.data]);

 const persistSettings = async (nextEnabled: boolean, rawKeepCount: string) => {
  if (saving) return;
  const parsed = Number(rawKeepCount.trim() === '' ? 7 : rawKeepCount);
  if (!Number.isInteger(parsed) || parsed < 1 || parsed > 30) {
   setError('保留份数必须为 1–30 之间的整数。');
   return;
  }
  setSaving(true);
  setError('');
  setStatus('');
  try {
   const saved = await api<AutoBackupsResponse>('/backups/settings', 'PUT', {
    enabled: nextEnabled,
    keep_count: parsed,
   });
   queryClient.setQueryData(['backups'], saved);
   setEnabled(!!saved.enabled);
   setKeepCount(String(saved.keep_count || parsed));
   setStatus('自动备份设置已保存。');
  } catch (e) {
   setError((e as Error).message || '操作失败，请检查连接后重试。');
  } finally {
   setSaving(false);
  }
 };

 const runSnapshot = async () => {
  if (running) return;
  setRunning(true);
  setError('');
  setStatus('');
  try {
   const updated = await api<AutoBackupsResponse>('/backups/run', 'POST');
   queryClient.setQueryData(['backups'], updated);
   setStatus('快照备份已创建。');
  } catch (e) {
   setError((e as Error).message || '操作失败，请检查连接后重试。');
  } finally {
   setRunning(false);
  }
 };

 const openBackupsDir = async () => {
  if (!desktop) return;
  setError('');
  try {
   await desktop.openDir('backups');
  } catch (e) {
   setError((e as Error).message || '无法打开备份文件夹。');
  }
 };

 const items = backupsQuery.data?.items ?? [];

 return <div className="auto-backups">
  <div className="settings-card">
   <Row
    title="启用自动定时备份"
    description="启用后将定期生成工作空间 ZIP 快照，并按保留份数自动轮转清理旧快照。"
    htmlFor="auto-backup-enabled"
   >
    <input
     id="auto-backup-enabled"
     type="checkbox"
     role="switch"
     disabled={backupsQuery.isPending || saving}
     checked={enabled}
     onChange={event => {
      const next = event.target.checked;
      setEnabled(next);
      void persistSettings(next, keepCount);
     }}
    />
   </Row>
   <Row
    title="保留份数"
    description="最多保留最近的 1–30 份自动快照，默认 7 份。"
    htmlFor="auto-backup-keep-count"
   >
    <div className="settings-inline-control">
     <input
      id="auto-backup-keep-count"
      type="number"
      min={1}
      max={30}
      value={keepCount}
      disabled={backupsQuery.isPending || saving}
      onChange={event => {
       setKeepCount(event.target.value);
       setStatus('');
       setError('');
      }}
     />
     <button
      type="button"
      disabled={backupsQuery.isPending || saving}
      onClick={() => void persistSettings(enabled, keepCount)}
     >
      {saving ? t("正在保存…") : t("保存")}
     </button>
    </div>
   </Row>
   <Row
    title="手动快照"
    description={backupsQuery.data?.backups_dir ? t("快照保存目录：{dir}", { dir: backupsQuery.data.backups_dir }) : '立即生成一份完整工作空间快照。'}
   >
    <div className="setting-actions">
     <button type="button" disabled={running} onClick={() => void runSnapshot()}>
      {running ? t("正在创建快照…") : t("立即创建快照")}
     </button>
     {desktop && (
      <button type="button" onClick={() => void openBackupsDir()}>
       {t("打开备份文件夹")}
      </button>
     )}
    </div>
   </Row>
   <div className="setting-row backup-history-row">
    <div className="setting-copy">
     <span className="setting-title">{t("历史快照")}</span>
     {backupsQuery.isPending ? (
      <p>{t("正在读取…")}</p>
     ) : items.length === 0 ? (
      <p>{t("暂无自动备份快照。")}</p>
     ) : (
      <ul className="backup-snapshot-list" aria-label={t("历史快照列表")}>
       {items.map(item => (
        <li key={item.name} className="backup-snapshot-item">
         <span className="backup-snapshot-name">{item.name}</span>
         <span className="backup-snapshot-meta">
          <span>{formatFileSize(item.size)}</span>
          <time dateTime={new Date(item.created_at).toISOString()}>
           {new Date(item.created_at).toLocaleString(language)}
          </time>
         </span>
        </li>
       ))}
      </ul>
     )}
    </div>
   </div>
  </div>
  {backupsQuery.isError && (
   <p className="settings-error">
    {t("自动备份信息读取失败。")}
    <button type="button" onClick={() => void backupsQuery.refetch()}>{t("重试")}</button>
   </p>
  )}
  {status && <p role="status" className="settings-feedback">{t(status)}</p>}
  {error && <p role="alert" className="settings-error">{translateError(error)}</p>}
 </div>;
}

export type DesktopConnection = {
 mode: 'local' | 'remote';
 data_dir: string;
 backups_dir: string;
 remote_url: string;
 has_token: boolean;
};

function DesktopConnectionSettings() {
 useI18n();
 const queryClient = useQueryClient();
 const desktop = getDesktopBridge();
 const connectionQuery = useQuery({
  queryKey: ['desktop-connection'],
  queryFn: () => api<DesktopConnection>('/desktop/connection'),
 });
 const [mode, setMode] = useState<'local' | 'remote'>('local');
 const [remoteUrl, setRemoteUrl] = useState('');
 const [token, setToken] = useState('');
 const [clearToken, setClearToken] = useState(false);
 const [testing, setTesting] = useState(false);
 const [testStatus, setTestStatus] = useState('');
 const [testError, setTestError] = useState('');
 const [saving, setSaving] = useState(false);
 const [saveStatus, setSaveStatus] = useState('');
 const [saveError, setSaveError] = useState('');

 useEffect(() => {
  if (!connectionQuery.data) return;
  setMode(connectionQuery.data.mode === 'remote' ? 'remote' : 'local');
  setRemoteUrl(connectionQuery.data.remote_url ?? '');
  setToken('');
  setClearToken(false);
 }, [connectionQuery.data]);

 const data = connectionQuery.data;
 const hasToken = !!data?.has_token;

 const testConnection = async () => {
  if (testing) return;
  const trimmed = remoteUrl.trim();
  if (!trimmed) {
   setTestError('请输入远程服务器地址。');
   return;
  }
  setTesting(true);
  setTestStatus('');
  setTestError('');
  try {
   const payload: Record<string, unknown> = { remote_url: trimmed };
   if (clearToken) {
    payload.clear_token = true;
   } else if (token.trim()) {
    payload.token = token.trim();
   }
   const result = await api<{ ok: boolean; version: string }>('/desktop/connection/test', 'POST', payload);
   setTestStatus(t('连接成功，远程版本：{version}', { version: result.version || 'unknown' }));
  } catch (e) {
   setTestError((e as Error).message || '远程连接测试失败，请检查地址与访问密钥。');
  } finally {
   setTesting(false);
  }
 };

 const saveConnection = async (event: FormEvent) => {
  event.preventDefault();
  if (saving) return;
  setSaveStatus('');
  setSaveError('');
  if (mode === 'remote' && !remoteUrl.trim()) {
   setSaveError('请输入远程服务器地址。');
   return;
  }
  setSaving(true);
  try {
   const payload: Record<string, unknown> = { mode };
   if (mode === 'remote') {
    payload.remote_url = remoteUrl.trim();
    if (clearToken) {
     payload.clear_token = true;
    } else if (token.trim()) {
     payload.token = token.trim();
    }
   }
   const saved = await api<DesktopConnection>('/desktop/connection', 'PUT', payload);
   queryClient.clear();
   queryClient.setQueryData(['desktop-connection'], saved);
   void queryClient.invalidateQueries({ queryKey: ['config'] });
   void queryClient.invalidateQueries({ queryKey: ['desktop-connection'] });
   setMode(saved.mode === 'remote' ? 'remote' : 'local');
   setRemoteUrl(saved.remote_url ?? '');
   setToken('');
   setClearToken(false);
   setSaveStatus('连接模式已保存，工作空间数据将重新加载。');
  } catch (e) {
   setSaveError((e as Error).message || '操作失败，请检查连接后重试。');
  } finally {
   setSaving(false);
  }
 };

 const openDataDir = async () => {
  if (!desktop) return;
  setSaveError('');
  try {
   await desktop.openDir('data');
  } catch (e) {
   setSaveError((e as Error).message || '无法打开数据文件夹。');
  }
 };

 return <div className="settings-group-stack" id="settings-desktop">
  {connectionQuery.isError && (
   <p role="alert" className="settings-error">
    {t("桌面连接配置读取失败。")}
    <button type="button" onClick={() => void connectionQuery.refetch()}>{t("重试")}</button>
   </p>
  )}

  <form onSubmit={event => void saveConnection(event)} className="settings-group-stack">
   <div className="settings-block">
    <h3 className="settings-block-title">{t("运行模式")}</h3>
    <div className="settings-card">
     <Row title="连接模式" description="选择使用本机离线数据或连接自部署的远程 Nestory 实例。" htmlFor="desktop-connection-mode">
      <select
       id="desktop-connection-mode"
       value={mode}
       disabled={connectionQuery.isPending || saving}
       onChange={event => {
        setMode(event.target.value === 'remote' ? 'remote' : 'local');
        setSaveStatus('');
        setSaveError('');
        setTestStatus('');
        setTestError('');
       }}
      >
       <option value="local">{t("本机离线模式")}</option>
       <option value="remote">{t("远程 Nestory 服务器")}</option>
      </select>
     </Row>

     {mode === 'local' && (
      <Row title="本机数据目录" description="离线模式下所有项目、笔记、附件与备份都保存在本机目录中。">
       <div className="desktop-dir-control">
        <code className="settings-path">{data?.data_dir || t("正在读取…")}</code>
        {desktop && (
         <button type="button" onClick={() => void openDataDir()}>
          {t("打开数据文件夹")}
         </button>
        )}
       </div>
      </Row>
     )}

     {mode === 'remote' && (
      <>
       <Row title="远程服务器地址" description="填写自部署 Nestory 的完整访问地址（如 https://notes.example.com）。" htmlFor="desktop-remote-url">
        <input
         id="desktop-remote-url"
         type="url"
         value={remoteUrl}
         disabled={connectionQuery.isPending || saving || testing}
         placeholder="https://nestory.example.com"
         onChange={event => {
          setRemoteUrl(event.target.value);
          setTestStatus('');
          setTestError('');
          setSaveStatus('');
          setSaveError('');
         }}
        />
       </Row>
       <Row
        title="访问密钥"
        description={hasToken && !clearToken ? '已保存密钥，留空保持不变；输入新密钥可覆盖。' : '如果远程实例启用了访问密钥，请在此填写。'}
        htmlFor="desktop-remote-token"
       >
        <div className="settings-password-field">
         <input
          id="desktop-remote-token"
          type="password"
          autoComplete="new-password"
          value={token}
          disabled={connectionQuery.isPending || saving || testing}
          placeholder={
           clearToken
            ? t("保存后将清空已保存的密钥")
            : hasToken
             ? t("已保存密钥")
             : t("可选，输入远程访问密钥")
          }
          onChange={event => {
           if (clearToken) setClearToken(false);
           setToken(event.target.value);
           setTestStatus('');
           setTestError('');
           setSaveStatus('');
           setSaveError('');
          }}
         />
         {hasToken && !clearToken && (
          <button
           type="button"
           disabled={connectionQuery.isPending || saving || testing}
           onClick={() => {
            setClearToken(true);
            setToken('');
            setTestStatus('');
            setTestError('');
            setSaveStatus('');
            setSaveError('');
           }}
          >
           {t("清除密钥")}
          </button>
         )}
         {hasToken && clearToken && (
          <button
           type="button"
           disabled={connectionQuery.isPending || saving || testing}
           onClick={() => {
            setClearToken(false);
            setTestStatus('');
            setTestError('');
            setSaveStatus('');
            setSaveError('');
           }}
          >
           {t("取消清除")}
          </button>
         )}
        </div>
       </Row>
       <Row title="连通性检查" description="保存前验证远程服务器地址与访问密钥是否可用。">
        <button
         type="button"
         disabled={connectionQuery.isPending || saving || testing || !remoteUrl.trim()}
         onClick={() => void testConnection()}
        >
         {testing ? t("正在测试…") : t("测试连接")}
        </button>
       </Row>
      </>
     )}
    </div>

    {testStatus && <p role="status" className="settings-feedback">{testStatus}</p>}
    {testError && <p role="alert" className="settings-error">{translateError(testError)}</p>}

    <div className="settings-form-actions">
     <button type="submit" className="primary" disabled={connectionQuery.isPending || saving || testing}>
      {saving ? t("正在切换…") : t("保存并切换")}
     </button>
    </div>
    {saveStatus && <p role="status" className="settings-feedback">{t(saveStatus)}</p>}
    {saveError && <p role="alert" className="settings-error">{translateError(saveError)}</p>}
   </div>
  </form>
 </div>;
}

type SmtpSecurity = 'auto' | 'tls' | 'starttls';

export type NotificationSettings = {
 enabled: boolean;
 smtp_host: string;
 smtp_port: number;
 smtp_security: SmtpSecurity;
 smtp_username: string;
 smtp_password: string;
 password_set: boolean;
 smtp_from: string;
 notify_to: string;
 public_url: string;
 updated_at?: number | string;
};

type NotificationForm = {
 enabled: boolean;
 smtp_host: string;
 smtp_port: string;
 smtp_security: SmtpSecurity;
 smtp_username: string;
 smtp_password: string;
 smtp_from: string;
 notify_to: string;
 public_url: string;
};

const emptyNotificationForm: NotificationForm = {
 enabled: false,
 smtp_host: '',
 smtp_port: '465',
 smtp_security: 'auto',
 smtp_username: '',
 smtp_password: '',
 smtp_from: '',
 notify_to: '',
 public_url: '',
};

function toNotificationForm(data: NotificationSettings): NotificationForm {
 return {
  enabled: !!data.enabled,
  smtp_host: data.smtp_host ?? '',
  smtp_port: String(data.smtp_port && data.smtp_port > 0 ? data.smtp_port : 465),
  smtp_security: data.smtp_security === 'tls' || data.smtp_security === 'starttls' ? data.smtp_security : 'auto',
  smtp_username: data.smtp_username ?? '',
  smtp_password: '',
  smtp_from: data.smtp_from ?? '',
  notify_to: data.notify_to ?? '',
  public_url: data.public_url ?? '',
 };
}

function isConfigured(data?: NotificationSettings): boolean {
 return !!(data && data.smtp_host.trim() && data.smtp_from.trim() && data.notify_to.trim());
}

function MailNotifications() {
 useI18n();
 const queryClient = useQueryClient();
 const settingsQuery = useQuery({
  queryKey: ['notifications-settings'],
  queryFn: () => api<NotificationSettings>('/notifications/settings'),
 });
 const [form, setForm] = useState<NotificationForm>(emptyNotificationForm);
 const [clearPassword, setClearPassword] = useState(false);
 const [saving, setSaving] = useState(false);
 const [saveStatus, setSaveStatus] = useState('');
 const [saveError, setSaveError] = useState('');
 const [testBusy, setTestBusy] = useState(false);
 const [testStatus, setTestStatus] = useState('');
 const [testError, setTestError] = useState('');

 useEffect(() => {
  if (!settingsQuery.data) return;
  setForm(toNotificationForm(settingsQuery.data));
  setClearPassword(false);
 }, [settingsQuery.data]);

 const data = settingsQuery.data;
 const configured = isConfigured(data);
 const passwordSet = !!data?.password_set;
 const statusLabel = settingsQuery.isPending
  ? '正在读取…'
  : configured && data?.enabled
   ? '已开启'
   : configured
    ? '已配置（未启用）'
    : '未配置';

 const updateField = <K extends keyof NotificationForm>(key: K, value: NotificationForm[K]) => {
  setForm(prev => ({ ...prev, [key]: value }));
  setSaveStatus('');
  setSaveError('');
 };

 const saveConfig = async (event: FormEvent) => {
  event.preventDefault();
  if (saving) return;
  setSaveStatus('');
  setSaveError('');
  const portText = form.smtp_port.trim();
  const port = portText === '' ? 465 : Number(portText);
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
   setSaveError('SMTP 端口必须为 1–65535 之间的整数。');
   return;
  }
  setSaving(true);
  try {
   const payload: Record<string, unknown> = {
    enabled: form.enabled,
    smtp_host: form.smtp_host.trim(),
    smtp_port: port,
    smtp_security: form.smtp_security,
    smtp_username: form.smtp_username.trim(),
    smtp_password: clearPassword ? '' : form.smtp_password,
    smtp_from: form.smtp_from.trim(),
    notify_to: form.notify_to.trim(),
    public_url: form.public_url.trim(),
   };
   if (clearPassword) payload.clear_password = true;
   const saved = await api<NotificationSettings>('/notifications/settings', 'PUT', payload);
   queryClient.setQueryData(['notifications-settings'], saved);
   setForm(toNotificationForm(saved));
   setClearPassword(false);
   setSaveStatus('邮件通知配置已保存并立即生效。');
  } catch (e) {
   setSaveError((e as Error).message || '操作失败，请检查连接后重试。');
  } finally {
   setSaving(false);
  }
 };

 const sendTest = async () => {
  if (!configured || testBusy) return;
  setTestBusy(true);
  setTestStatus('');
  setTestError('');
  try {
   await api('/notifications/test', 'POST');
   setTestStatus('已发送，请检查收件箱（含垃圾邮件）。');
  } catch (e) {
   const err = e as { status?: number; message?: string };
   if (err.status === 429) setTestError('请稍后再试（30 秒内只能发送一次）。');
   else if (err.status === 409) setTestError(err.message || '邮件通知尚未配置完整，请先填写并保存 SMTP 配置。');
   else setTestError(err.message || '操作失败，请检查连接后重试。');
  } finally {
   setTestBusy(false);
  }
 };

 return <div className="settings-group-stack" id="settings-notifications">
  {settingsQuery.isError && (
   <p role="alert" className="settings-error">
    {t("邮件通知配置读取失败。")}
    <button type="button" onClick={() => void settingsQuery.refetch()}>{t("重试")}</button>
   </p>
  )}

  <form onSubmit={event => void saveConfig(event)} className="settings-group-stack">
   <div className="settings-block">
    <h3 className="settings-block-title">{t("状态概览")}</h3>
    <div className="settings-card">
     <Row
      title="启用邮件通知"
      description="开启后将按日程提醒和任务截止日期自动发送邮件。"
      htmlFor="notifications-enabled"
     >
      <input
       id="notifications-enabled"
       type="checkbox"
       role="switch"
       disabled={settingsQuery.isPending || saving}
       checked={form.enabled}
       onChange={event => updateField('enabled', event.target.checked)}
      />
     </Row>
     <Row
      title="当前配置状态"
      description="任务在截止日期当天 9:00 汇总提醒；日程按每条日程的提醒设置发送。"
     >
      <span className="settings-value">{t(statusLabel)}</span>
     </Row>
    </div>
   </div>

   <div className="settings-block">
    <h3 className="settings-block-title">{t("SMTP 服务器配置")}</h3>
    <div className="settings-card">
     <Row title="SMTP 主机" htmlFor="smtp-host">
      <input
       id="smtp-host"
       type="text"
       value={form.smtp_host}
       disabled={settingsQuery.isPending || saving}
       placeholder="smtp.qq.com"
       onChange={event => updateField('smtp_host', event.target.value)}
      />
     </Row>
     <Row title="SMTP 端口" description="默认 465（TLS）或 587（STARTTLS）。" htmlFor="smtp-port">
      <input
       id="smtp-port"
       type="number"
       min={1}
       max={65535}
       value={form.smtp_port}
       disabled={settingsQuery.isPending || saving}
       placeholder="465"
       onChange={event => updateField('smtp_port', event.target.value)}
      />
     </Row>
     <Row title="加密方式" description="自动模式下，465 端口使用 TLS，其他端口使用 STARTTLS。" htmlFor="smtp-security">
      <select
       id="smtp-security"
       value={form.smtp_security}
       disabled={settingsQuery.isPending || saving}
       onChange={event => updateField('smtp_security', event.target.value as SmtpSecurity)}
      >
       <option value="auto">{t("自动")}</option>
       <option value="tls">TLS</option>
       <option value="starttls">STARTTLS</option>
      </select>
     </Row>
     <Row title="用户名" htmlFor="smtp-username">
      <input
       id="smtp-username"
       type="text"
       value={form.smtp_username}
       disabled={settingsQuery.isPending || saving}
       placeholder="me@qq.com"
       onChange={event => updateField('smtp_username', event.target.value)}
      />
     </Row>
     <Row title="密码 / 授权码" description="QQ、163、Gmail 等邮箱请使用授权码或应用专用密码。" htmlFor="smtp-password">
      <div className="settings-password-field">
       <input
        id="smtp-password"
        type="password"
        autoComplete="new-password"
        value={form.smtp_password}
        disabled={settingsQuery.isPending || saving}
        placeholder={
         clearPassword
          ? t("保存后将清空已保存的密码")
          : passwordSet
           ? t("已保存，留空保持不变")
           : t("请输入 SMTP 密码或授权码")
        }
        onChange={event => {
         if (clearPassword) setClearPassword(false);
         updateField('smtp_password', event.target.value);
        }}
       />
       {passwordSet && !clearPassword && (
        <button
         type="button"
         disabled={settingsQuery.isPending || saving}
         onClick={() => {
          setClearPassword(true);
          updateField('smtp_password', '');
         }}
        >
         {t("清除密码")}
        </button>
       )}
       {passwordSet && clearPassword && (
        <button
         type="button"
         disabled={settingsQuery.isPending || saving}
         onClick={() => setClearPassword(false)}
        >
         {t("取消清除")}
        </button>
       )}
      </div>
     </Row>
     <Row title="发件人" htmlFor="smtp-from">
      <input
       id="smtp-from"
       type="text"
       value={form.smtp_from}
       disabled={settingsQuery.isPending || saving}
       placeholder="Nestory <me@qq.com>"
       onChange={event => updateField('smtp_from', event.target.value)}
      />
     </Row>
     <Row title="收件人" description="多个邮箱请用英文逗号分隔。" htmlFor="smtp-notify-to">
      <input
       id="smtp-notify-to"
       type="text"
       value={form.notify_to}
       disabled={settingsQuery.isPending || saving}
       placeholder="me@qq.com"
       onChange={event => updateField('notify_to', event.target.value)}
      />
     </Row>
     <Row title="应用访问地址" description="可选，用于在提醒邮件中附带打开链接。" htmlFor="smtp-public-url">
      <input
       id="smtp-public-url"
       type="url"
       value={form.public_url}
       disabled={settingsQuery.isPending || saving}
       placeholder="http://127.0.0.1:8080"
       onChange={event => updateField('public_url', event.target.value)}
      />
     </Row>
    </div>
    <div className="settings-form-actions">
     <button type="submit" className="primary" disabled={settingsQuery.isPending || saving}>
      {saving ? t("正在保存…") : t("保存配置")}
     </button>
    </div>
    {saveStatus && <p role="status" className="settings-feedback">{t(saveStatus)}</p>}
    {saveError && <p role="alert" className="settings-error">{translateError(saveError)}</p>}
   </div>
  </form>

  <div className="settings-block">
   <h3 className="settings-block-title">{t("测试邮件")}</h3>
   <div className="settings-card">
    <Row title="测试发送" description="使用当前已保存的 SMTP 配置发送一封测试邮件。">
     <button type="button" disabled={!configured || testBusy || settingsQuery.isPending} onClick={() => void sendTest()}>
      {testBusy ? t("正在发送…") : t("发送测试邮件")}
     </button>
    </Row>
   </div>
   {testStatus && <p role="status" className="settings-feedback">{t(testStatus)}</p>}
   {testError && <p role="alert" className="settings-error">{translateError(testError)}</p>}
   <p className="settings-help">
    {t("查看常见邮箱（QQ、163、Gmail 等）的 SMTP 配置与排查说明：")}
    <a href={repository+'/blob/main/docs/configuration.md#邮件通知'} target="_blank" rel="noreferrer">
     {t("配置说明")}<span aria-hidden="true">↗</span>
    </a>
   </p>
  </div>
 </div>;
}

export function SettingsPage({ onClose }: { onClose?: () => void }) {
 const {language}=useI18n();
 const settings=useSettings();
 const storageError=useSettingsStorageError();
 const [active, setActive] = useState<GroupId>(initialGroup);
 const [query, setQuery] = useState('');
 const [notice,setNotice]=useState('');
 const [error,setError]=useState('');
 const preferenceInput=useRef<HTMLInputElement>(null);
 const config=useQuery({queryKey:['config'],queryFn:()=>api<{timezone:string;version:string;desktop?:boolean}>('/config')});
 const isDesktop = config.data?.desktop === true || isDesktopBridgeAvailable();
 const navSections = baseNavSections.map(sec => ({
  ...sec,
  items: sec.items.filter(item => item.id !== 'desktop' || isDesktop),
 }));
 const effectiveActive: GroupId = active === 'desktop' && !isDesktop ? 'general' : active;

 useEffect(() => {
  if (!onClose) return;
  const onKeyDown = (event: KeyboardEvent) => {
   if (event.key === 'Escape') onClose();
  };
  document.addEventListener('keydown', onKeyDown);
  return () => document.removeEventListener('keydown', onKeyDown);
 }, [onClose]);

 const q = query.trim().toLowerCase();
 const filteredSections = navSections
  .map(sec => ({
   ...sec,
   items: sec.items.filter(item => !q || t(item.label).toLowerCase().includes(q) || item.keywords.toLowerCase().includes(q)),
  }))
  .filter(sec => sec.items.length > 0);

 const currentItem = navSections.flatMap(s => s.items).find(i => i.id === effectiveActive) ?? navSections[0].items[0];

 return <div className="settings-stage">
  <section className="settings-window" aria-label={t("设置")}>
   <aside className="settings-sidebar">
    <div className="settings-search">
     <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>
     <input type="search" value={query} onChange={e => setQuery(e.target.value)} placeholder={t("搜索设置")} aria-label={t("搜索设置")} />
    </div>
    <nav className="settings-nav" aria-label={t("设置分类")}>
     {filteredSections.length === 0 ? (
      <p className="settings-nav-empty">{t("没有匹配的设置分类")}</p>
     ) : filteredSections.map(section => (
      <div key={section.title} className="settings-nav-group">
       <span className="settings-nav-group-title">{t(section.title)}</span>
       {section.items.map(item => (
        <button
         key={item.id}
         type="button"
         className={'settings-nav-item' + (effectiveActive === item.id ? ' active' : '')}
         aria-current={effectiveActive === item.id ? 'page' : undefined}
         onClick={() => setActive(item.id)}
        >
         <GroupIcon id={item.id} />
         <span>{t(item.label)}</span>
        </button>
       ))}
      </div>
     ))}
    </nav>
    <div className="settings-sidebar-footer">
     <img src="/icon.svg" width="26" height="26" alt="" />
     <div>
      <strong>Nestory</strong>
      <span className="settings-save-state" role="status">{storageError?t("仅本次会话有效"):t("偏好自动保存于此浏览器")}</span>
     </div>
    </div>
   </aside>

   <div className="settings-panel">
    {onClose && (
     <button type="button" className="settings-close" onClick={onClose} aria-label={t("关闭设置")}>
      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true"><path d="M18 6 6 18M6 6l12 12"/></svg>
     </button>
    )}
    <header className="settings-panel-header">
     <h1>{t(currentItem.label)}</h1>
     <p>{t(groupDescriptions[effectiveActive])}</p>
    </header>

    {storageError && <p className="settings-error" role="alert">{translateError(storageError)} <button onClick={() => saveSettings(readSettings())}>{t("重试保存")}</button></p>}

    <div className="settings-panel-body">
     {effectiveActive === 'general' && (
      <div className="settings-group-stack">
       <div className="settings-block">
        <h3 className="settings-block-title">{t("基础偏好")}</h3>
        <div className="settings-card">
         <Row title="语言" description="选择界面语言，内容保持原样。"><Choice name="语言" setting="language" options={[["zh-CN","简体中文"],["en","English"]]}/></Row>
         <Row title="启动时打开" description="重新打开应用时，从你习惯的位置开始；直接访问链接不受影响。"><Choice name="启动时打开" setting="startup" options={[[ 'workspace','工作台'],['last','上次访问的位置']]}/></Row>
        </div>
       </div>
      </div>
     )}

     {effectiveActive === 'appearance' && (
      <div className="settings-group-stack">
       <div className="settings-block">
        <h3 className="settings-block-title">{t("主题与视觉")}</h3>
        <div className="settings-theme-preview" aria-hidden="true"><div className="preview-sidebar"><i/><i/><i/></div><div className="preview-content"><strong>Nestory</strong><span>{t("给想法一个安放的地方。")}</span><div><i/><i/><i/></div></div></div>
        <div className="settings-card">
         <Row title="主题" description="跟随系统时，自动适应设备的浅色与深色外观。"><Choice name="主题" setting="theme" options={[[ 'system','跟随系统'],['light','浅色'],['dark','深色']]}/></Row>
        </div>
       </div>
       <div className="settings-block">
        <h3 className="settings-block-title">{t("排版与密度")}</h3>
        <div className="settings-card">
         <Row title="界面字号" description="调整导航、列表与控件的文字大小。"><Choice name="界面字号" setting="fontSize" options={[[13,'小'],[14,'标准'],[16,'大']]}/></Row>
         <Row title="布局密度" description="舒适布局保留更多留白；紧凑布局让列表容纳更多内容。"><Choice name="布局密度" setting="density" options={[[ 'comfortable','舒适'],['compact','紧凑']]}/></Row>
        </div>
       </div>
      </div>
     )}

     {effectiveActive === 'calendar' && (
      <div className="settings-group-stack">
       <div className="settings-block">
        <h3 className="settings-block-title">{t("日历偏好")}</h3>
        <div className="settings-card">
         <Row title="每周起始日"><Choice name="每周起始日" setting="firstDay" options={[[1,'星期一'],[0,'星期日']]}/></Row>
         <Row title="时间格式"><Choice name="时间格式" setting="hourCycle" options={[[ '24','24 小时制'],['12','12 小时制']]}/></Row>
         <Row title="默认日历视图" description="用于工作台和尚未设置视图的项目，保留各项目已选的视图。"><Choice name="默认日历视图" setting="calendarView" options={[[ 'dayGridMonth','月视图'],['timeGridWeek','周视图']]}/></Row>
        </div>
       </div>
       <div className="settings-block">
        <h3 className="settings-block-title">{t("时区与日程")}</h3>
        <div className="settings-card">
         <Row title="新日程默认时长" description="点击日期或新建日程时使用；拖选时保留你选择的时间范围。"><Choice name="新日程默认时长" setting="eventDuration" options={[[15,'15 分钟'],[30,'30 分钟'],[60,'1 小时'],[90,'1.5 小时'],[120,'2 小时']]}/></Row>
         <Row title="工作空间时区" description="使用部署时指定的时区，统一用于日历、日程和日期筛选。"><span className="settings-value">{config.data?.timezone ?? t("正在读取…")}</span></Row>
        </div>
        <details className="settings-help"><summary>{t("如何修改时区")}</summary><p>{t("在部署目录的")}<code>.env</code> {t("中设置")}<code>APP_TIMEZONE</code>{t("（例如 Asia/Shanghai 或 UTC），运行")}<code>docker compose up -d --no-build noteapp</code> {t("后刷新应用。时区不会随设备系统设置自动改变。")}</p></details>
       </div>
      </div>
     )}

     {effectiveActive === 'editor' && (
      <div className="settings-group-stack">
       <div className="settings-block">
        <h3 className="settings-block-title">{t("写作体验")}</h3>
        <div className="settings-card">
         <Row title="正文字号" description="用于笔记、任务和日程的正文。"><Choice name="正文字号" setting="editorFontSize" options={[[14,'14 px'],[15,'15 px · 标准'],[17,'17 px'],[19,'19 px']]}/></Row>
         <Row title="正文宽度" description="标准宽度适合长文阅读；宽版为表格和代码留出更多空间。"><Choice name="正文宽度" setting="editorWidth" options={[[ 'standard','标准'],['wide','宽版']]}/></Row>
         <div className="setting-row"><label className="setting-copy" htmlFor="spell-check"><span className="setting-title">{t("拼写检查")}</span><span className="setting-description">{t("使用浏览器的拼写检查，支持的语言由浏览器决定。")}</span></label><input id="spell-check" type="checkbox" role="switch" checked={settings.spellCheck} onChange={event=>updateSettings({spellCheck:event.target.checked})}/></div>
        </div>
        <div className="settings-writing-preview" style={{fontSize:settings.editorFontSize}}><span>{t("正文预览")}</span><p>{t("把零散的想法写下来，")}<br/>{t("让下一步行动自然发生。")}</p></div>
       </div>
      </div>
     )}

     {effectiveActive === 'notifications' && <MailNotifications/>}

     {effectiveActive === 'data' && (
      <div className="settings-group-stack">
       <div className="settings-block">
        <h3 className="settings-block-title">{t("自动定时备份")}</h3>
        <AutoBackups/>
       </div>
       <div className="settings-block">
        <h3 className="settings-block-title">{t("工作空间迁移")}</h3>
        <WorkspaceTransfer/>
       </div>
       <div className="settings-block">
        <h3 className="settings-block-title">{t("偏好备份与重置")}</h3>
        <div className="settings-card">
         <Row title="个人设置" description="单独保存或迁移本页偏好；项目视图和工作空间数据不包含在内。"><div className="setting-actions"><button onClick={()=>{
          download(new Blob([JSON.stringify({format:'nestory-preferences',version:1,settings:readSettings()},null,2)],{type:'application/json'}),'nestory-preferences.json');setNotice('个人设置已下载。');
         }}>{t("导出设置")}</button><button onClick={()=>preferenceInput.current?.click()}>{t("导入设置")}</button></div></Row>
         <Row title="恢复默认偏好" description="重置本页设置和各项目的视图、排序与筛选，保留内容、附件和未保存草稿。"><button onClick={()=>{
          if(!window.confirm(t("恢复所有默认偏好？各项目的视图、排序和筛选也会重置，内容和未保存草稿会保留。")))return;
          setError('');setNotice('');if(resetPreferences())setNotice('已恢复默认偏好。');else setError('部分偏好未能重置，请检查浏览器存储权限后重试。');
         }}>{t("恢复默认偏好")}</button></Row>
        </div>
        <input ref={preferenceInput} aria-label={t("个人设置文件")} hidden type="file" accept=".json,application/json" onChange={async event=>{
         const file=event.target.files?.[0];event.target.value='';if(!file)return;setError('');setNotice('');
         try{
          if(file.size>65536)throw Error('设置文件过大，请选择 Nestory 导出的设置 JSON。');
          const data=JSON.parse(await file.text());
          if(data.format!=='nestory-preferences'||data.version!==1||!data.settings||typeof data.settings!=='object'||Array.isArray(data.settings))throw Error('这不是受支持的 Nestory 设置文件。');
          const normalized=normalizeSettings(data.settings);
          if(Object.keys(defaultSettings).some(key=>(key !== 'language' || Object.hasOwn(data.settings, key)) && data.settings[key]!==normalized[key as keyof Settings]))throw Error('设置文件包含无效或缺失的选项，请重新导出。');
          if(saveSettings(normalized))setNotice('个人设置已导入并生效。');
         }catch(error){setError((error as Error).message);}
        }}/>
        {notice && <p role="status" className="settings-feedback">{t(notice)}</p>}
        {error && <p role="alert" className="settings-error">{translateError(error)}</p>}
        <details className="settings-help"><summary>{t("工作空间迁移说明")}</summary><p>{t("由你主动导出 ZIP，在空 Nestory 实例中恢复内容。超过在线上限的数据可手动使用仓库提供的离线迁移工具；这些操作没有定时任务。")}</p><a href={repository+'/blob/main/docs/'+(language === 'en' ? 'operations.en.md' : 'operations.md')} target="_blank" rel="noreferrer">{t("查看数据迁移指南")}<span aria-hidden="true">↗</span></a></details>
       </div>
      </div>
     )}

     {effectiveActive === 'desktop' && isDesktop && <DesktopConnectionSettings/>}

     {effectiveActive === 'about' && (
      <div className="settings-group-stack">
       <div className="settings-block">
        <h3 className="settings-block-title">{t("应用信息")}</h3>
        <div className="settings-card">
         <div className="settings-about-row">
          <img src="/icon.svg" width="40" height="40" alt=""/>
          <div>
           <strong>Nestory</strong>
           <p>{t("让想法、行动和时间，在同一个项目里相遇。")}</p>
          </div>
         </div>
         <Row title="前端版本"><span className="settings-value">{import.meta.env.VITE_APP_VERSION || 'development'}</span></Row>
         <Row title="后端版本"><span className="settings-value">{config.data?.version ?? t("正在读取…")}</span></Row>
         <Row title="开源许可"><span className="settings-value">MIT License</span></Row>
        </div>
        <div className="settings-links"><a href={repository+'/blob/main/'+(language === 'en' ? 'README.md' : 'README.zh-CN.md')} target="_blank" rel="noreferrer">{t("使用说明 ↗")}</a><a href={repository} target="_blank" rel="noreferrer">{t("开源地址 ↗")}</a></div>
       </div>
      </div>
     )}

     {config.isError && <p role="alert" className="settings-error">{t("工作空间信息读取失败。")}<button onClick={()=>void config.refetch()}>{t("重试")}</button></p>}
    </div>
   </div>
  </section>
 </div>;
}
