import {t, useI18n, translateError} from "../../i18n";
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../../app/api';
import { defaultSettings, normalizeSettings, readSettings, resetPreferences, saveSettings, updateSettings, useSettings, useSettingsStorageError, type Settings } from './preferences';
import './settings.css';

type GroupId = 'general' | 'appearance' | 'calendar' | 'editor' | 'notifications' | 'data' | 'about';

const navSections: readonly { title: string; items: readonly { id: GroupId; label: string; keywords: string }[] }[] = [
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
 data: '导出或恢复工作空间数据，以及管理个人偏好备份。',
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
  case 'about':
   return <svg {...props}><circle cx="12" cy="12" r="10"/><path d="M12 16v-4M12 8h.01"/></svg>;
 }
}

function initialGroup(): GroupId {
 const raw = typeof window !== 'undefined' ? window.location.hash.replace(/^#settings-/, '') : '';
 if (raw === 'general' || raw === 'appearance' || raw === 'calendar' || raw === 'editor' || raw === 'notifications' || raw === 'data' || raw === 'about') return raw;
 return 'general';
}

function Row({title,description,children}:{title:string;description?:string;children:ReactNode}) {
 useI18n();
 return <div className="setting-row"><div className="setting-copy"><span className="setting-title">{t(title)}</span>{description && <p>{t(description)}</p>}</div><div className="setting-control">{children}</div></div>;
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

type NotificationConfig = {enabled:boolean;recipients:string[]};

function MailNotifications({config}:{config?:NotificationConfig}) {
 useI18n();
 const enabled=!!config?.enabled;
 const recipients=config?.recipients ?? [];
 const [busy,setBusy]=useState(false);
 const [status,setStatus]=useState('');
 const [error,setError]=useState('');
 const sendTest=async()=>{
  if(!enabled || busy)return;
  setBusy(true);setStatus('');setError('');
  try{
   await api('/notifications/test','POST');
   setStatus('已发送，请检查收件箱（含垃圾邮件）。');
  }catch(e){
   const failure=e as {status?:number;message?:string};
   if(failure.status===429)setError('请稍后再试（30 秒内只能发送一次）。');
   else setError(failure.message || '操作失败，请检查连接后重试。');
  }finally{setBusy(false);}
 };
 return <div className="settings-group-stack" id="settings-notifications">
  <div className="settings-block">
   <h3 className="settings-block-title">{t("邮件通知")}</h3>
   <div className="settings-card">
    <Row title="通知状态" description="凭据与收件地址只在部署目录的 .env 中配置。"><span className="settings-value">{enabled?t("已开启"):t("未配置")}</span></Row>
    {enabled && <Row title="收件地址"><span className="settings-value">{recipients.join(", ")}</span></Row>}
    <Row title="提醒规则" description="任务在截止日期当天 9:00 汇总提醒；日程按每条日程的提醒设置发送。"><span/></Row>
    <Row title="测试发送" description="发送一封测试邮件，确认 SMTP 配置可用。"><button disabled={!enabled || busy} onClick={()=>void sendTest()}>{busy?t("正在发送…"):t("发送测试邮件")}</button></Row>
   </div>
   {!enabled && <p className="settings-help">{t("邮件通知未配置。")}<a href={repository+'/blob/main/docs/configuration.md#邮件通知'} target="_blank" rel="noreferrer">{t("配置说明")}<span aria-hidden="true">↗</span></a></p>}
   {status && <p role="status" className="settings-feedback">{t(status)}</p>}
   {error && <p role="alert" className="settings-error">{translateError(error)}</p>}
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
 const config=useQuery({queryKey:['config'],queryFn:()=>api<{timezone:string;version:string;notifications?:{enabled:boolean;recipients:string[]}}>('/config')});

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

 const currentItem = navSections.flatMap(s => s.items).find(i => i.id === active) ?? navSections[0].items[0];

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
         className={'settings-nav-item' + (active === item.id ? ' active' : '')}
         aria-current={active === item.id ? 'page' : undefined}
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
     <p>{t(groupDescriptions[active])}</p>
    </header>

    {storageError && <p className="settings-error" role="alert">{translateError(storageError)} <button onClick={() => saveSettings(readSettings())}>{t("重试保存")}</button></p>}

    <div className="settings-panel-body">
     {active === 'general' && (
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

     {active === 'appearance' && (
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

     {active === 'calendar' && (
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

     {active === 'editor' && (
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

     {active === 'notifications' && <MailNotifications config={config.data?.notifications}/>}

     {active === 'data' && (
      <div className="settings-group-stack">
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

     {active === 'about' && (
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
