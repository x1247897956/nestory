import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { SettingsPage, type NotificationSettings } from './Settings';
import { readSettings, resetPreferences } from './preferences';

const defaultNotificationSettings: NotificationSettings = {
 enabled: false,
 smtp_host: '',
 smtp_port: 465,
 smtp_security: 'auto',
 smtp_username: '',
 smtp_password: '',
 password_set: false,
 smtp_from: '',
 notify_to: '',
 public_url: '',
 updated_at: 0,
};

function show(notifications?: Partial<NotificationSettings>) {
 const client = new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity}}});
 client.setQueryData(['config'],{timezone:'Asia/Shanghai',version:'v0.1.1+9f5e899'});
 if (notifications !== undefined) {
  client.setQueryData(['notifications-settings'],{...defaultNotificationSettings,...notifications});
 }
 render(<QueryClientProvider client={client}><SettingsPage/></QueryClientProvider>);
}

beforeEach(() => {vi.restoreAllMocks();vi.unstubAllGlobals();resetPreferences();});

it('presents all settings groups and persists a choice immediately', () => {
 show({});
 for (const name of ['通用','外观','日历与时间','编辑器','邮件通知','数据与维护','关于']) {
  fireEvent.click(screen.getByRole('button',{name}));
  expect(screen.getByRole('heading',{level:1,name})).toBeVisible();
 }
 fireEvent.click(screen.getByRole('button',{name:'外观'}));
 fireEvent.change(screen.getByLabelText('主题'),{target:{value:'dark'}});
 expect(document.documentElement.dataset.theme).toBe('dark');
 expect(readSettings().theme).toBe('dark');
 fireEvent.click(screen.getByRole('button',{name:'编辑器'}));
 fireEvent.change(screen.getByLabelText('正文字号'),{target:{value:'19'}});
 expect(document.documentElement.style.getPropertyValue('--editor-font-size')).toBe('19px');
 fireEvent.click(screen.getByRole('button',{name:'日历与时间'}));
 expect(screen.getByText('Asia/Shanghai',{selector:'span'})).toBeVisible();
 fireEvent.click(screen.getByRole('button',{name:'关于'}));
 expect(screen.getByText('v0.1.1+9f5e899')).toBeVisible();
 expect(screen.getByText('前端版本')).toBeVisible();
 expect(screen.getByText('后端版本')).toBeVisible();
 expect(screen.getByText('development')).toBeVisible();
});

it('only resets preferences after confirmation and preserves drafts', () => {
 show({});localStorage.setItem('noteapp:draft:1','my words');
 const confirm=vi.spyOn(window,'confirm').mockReturnValue(false);
 fireEvent.click(screen.getByRole('button',{name:'外观'}));
 fireEvent.change(screen.getByLabelText('主题'),{target:{value:'dark'}});
 fireEvent.click(screen.getByRole('button',{name:'数据与维护'}));
 fireEvent.click(screen.getByRole('button',{name:'恢复默认偏好'}));
 expect(readSettings().theme).toBe('dark');
 confirm.mockReturnValue(true);
 fireEvent.click(screen.getByRole('button',{name:'恢复默认偏好'}));
 expect(readSettings().theme).toBe('system');
 expect(localStorage.getItem('noteapp:draft:1')).toBe('my words');
});

it('shows failed workspace restoration and permits retry', async () => {
 vi.stubGlobal('fetch',vi.fn().mockResolvedValue(new Response(JSON.stringify({error:{message:'只能恢复到空工作空间'}}),{status:409})));
 show({});
 fireEvent.click(screen.getByRole('button',{name:'数据与维护'}));
 const file=new File(['zip'],'backup.zip',{type:'application/zip'});
 fireEvent.change(screen.getByLabelText('工作空间备份文件'),{target:{files:[file]}});
 fireEvent.click(screen.getByRole('button',{name:'恢复工作空间'}));
 await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('只能恢复到空工作空间'));
 expect(screen.getByRole('button',{name:'恢复工作空间'})).toBeEnabled();
});

it('places email notification settings between editor and data with default port 465 and disabled test button when unconfigured', () => {
 show({});
 const editor = screen.getByRole('button',{name:'编辑器'});
 const notifications = screen.getByRole('button',{name:'邮件通知'});
 const data = screen.getByRole('button',{name:'数据与维护'});
 expect(editor.compareDocumentPosition(notifications) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
 expect(notifications.compareDocumentPosition(data) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
 fireEvent.click(notifications);
 expect(screen.getByRole('heading',{level:1,name:'邮件通知'})).toBeVisible();
 expect(document.querySelector('#settings-notifications')).not.toBeNull();
 expect(screen.getByText('未配置')).toBeVisible();
 expect(screen.getByLabelText(/SMTP 端口/)).toHaveValue(465);
 expect(screen.getByLabelText(/加密方式/)).toHaveValue('auto');
 expect(screen.getByRole('link',{name:/配置说明/})).toHaveAttribute('href',expect.stringContaining('/docs/configuration.md#邮件通知'));
 expect(screen.getByRole('button',{name:'发送测试邮件'})).toBeDisabled();
});

it('saves SMTP settings via PUT, keeps saved password when blank, and supports explicit clear_password', async () => {
 show({
  enabled: true,
  smtp_host: 'smtp.qq.com',
  smtp_port: 465,
  smtp_security: 'tls',
  smtp_username: 'me@qq.com',
  password_set: true,
  smtp_from: 'Nestory <me@qq.com>',
  notify_to: 'me@qq.com',
  public_url: 'http://127.0.0.1:8080',
 });
 fireEvent.click(screen.getByRole('button',{name:'邮件通知'}));
 expect(screen.getByText('已开启')).toBeVisible();
 const passwordInput = screen.getByLabelText(/密码 \/ 授权码/);
 expect(passwordInput).toHaveAttribute('placeholder', '已保存，留空保持不变');
 expect(passwordInput).toHaveValue('');

 const fetchMock = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
  const body = JSON.parse(String(init?.body ?? '{}'));
  return Promise.resolve(new Response(JSON.stringify({
   ...defaultNotificationSettings,
   ...body,
   smtp_password: '',
   password_set: body.clear_password ? false : true,
  }), { status: 200 }));
 });
 vi.stubGlobal('fetch', fetchMock);

 fireEvent.change(screen.getByLabelText(/收件人/), { target: { value: 'a@qq.com, b@qq.com' } });
 fireEvent.click(screen.getByRole('button', { name: '保存配置' }));
 await waitFor(() => expect(screen.getByText('邮件通知配置已保存并立即生效。')).toBeVisible());
 expect(fetchMock).toHaveBeenCalledWith('/api/v1/notifications/settings', expect.objectContaining({ method: 'PUT' }));
 const firstPayload = JSON.parse(String(fetchMock.mock.calls[0][1].body));
 expect(firstPayload.smtp_password).toBe('');
 expect(firstPayload.clear_password).toBeUndefined();
 expect(firstPayload.notify_to).toBe('a@qq.com, b@qq.com');

 fireEvent.click(screen.getByRole('button', { name: '清除密码' }));
 expect(passwordInput).toHaveAttribute('placeholder', '保存后将清空已保存的密码');
 fireEvent.click(screen.getByRole('button', { name: '保存配置' }));
 await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
 const secondPayload = JSON.parse(String(fetchMock.mock.calls[1][1].body));
 expect(secondPayload.clear_password).toBe(true);
 expect(secondPayload.smtp_password).toBe('');
});

it('handles test email loading, success, 409, 429, and 502 responses', async () => {
 show({
  enabled: true,
  smtp_host: 'smtp.qq.com',
  smtp_port: 465,
  smtp_security: 'auto',
  smtp_username: 'me@qq.com',
  password_set: true,
  smtp_from: 'me@qq.com',
  notify_to: 'me@qq.com',
 });
 fireEvent.click(screen.getByRole('button',{name:'邮件通知'}));

 let resolve!: (response: Response) => void;
 const pendingFetch = vi.fn(() => new Promise<Response>(r => { resolve = r; }));
 vi.stubGlobal('fetch', pendingFetch);
 fireEvent.click(screen.getByRole('button',{name:'发送测试邮件'}));
 expect(pendingFetch).toHaveBeenCalledWith('/api/v1/notifications/test', expect.objectContaining({method:'POST'}));
 expect(screen.getByRole('button',{name:'正在发送…'})).toBeDisabled();
 resolve(new Response(JSON.stringify({status:'sent'}),{status:200}));
 await waitFor(() => expect(screen.getByText('已发送，请检查收件箱（含垃圾邮件）。')).toBeVisible());
 expect(screen.getByRole('button',{name:'发送测试邮件'})).toBeEnabled();

 const button = screen.getByRole('button',{name:'发送测试邮件'});
 vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({error:{code:'conflict',message:'邮件通知未配置，请先在设置页配置 SMTP 参数'}}),{status:409})));
 fireEvent.click(button);
 await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('邮件通知未配置，请先在设置页配置 SMTP 参数'));

 vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({error:{code:'rate_limited',message:'请稍后再试（30 秒内只能发送一次）'}}),{status:429})));
 fireEvent.click(button);
 await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('请稍后再试（30 秒内只能发送一次）。'));

 vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({error:{code:'smtp_auth',message:'SMTP 认证失败，请检查用户名和授权码'}}),{status:502})));
 fireEvent.click(button);
 await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('SMTP 认证失败，请检查用户名和授权码'));
});
