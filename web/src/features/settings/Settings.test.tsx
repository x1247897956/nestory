import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { SettingsPage } from './Settings';
import { readSettings, resetPreferences } from './preferences';

function show(notifications?: {enabled:boolean;recipients:string[]}) {
 const client = new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity}}});
 client.setQueryData(['config'],{timezone:'Asia/Shanghai',version:'v0.1.1+9f5e899',...(notifications?{notifications}:{})});
 render(<QueryClientProvider client={client}><SettingsPage/></QueryClientProvider>);
}
beforeEach(() => {vi.restoreAllMocks();resetPreferences();});
it('presents all settings groups and persists a choice immediately', () => {
 show();
 for (const name of ['通用','外观','日历与时间','编辑器','数据与维护','关于']) {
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
 show();localStorage.setItem('noteapp:draft:1','my words');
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
 show();
 fireEvent.click(screen.getByRole('button',{name:'数据与维护'}));
 const file=new File(['zip'],'backup.zip',{type:'application/zip'});
 fireEvent.change(screen.getByLabelText('工作空间备份文件'),{target:{files:[file]}});
 fireEvent.click(screen.getByRole('button',{name:'恢复工作空间'}));
 await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('只能恢复到空工作空间'));
 expect(screen.getByRole('button',{name:'恢复工作空间'})).toBeEnabled();
 vi.unstubAllGlobals();
});

it('places email notification settings between editor and data with a disabled test button when unconfigured', () => {
 show();
 const editor = screen.getByRole('button',{name:'编辑器'});
 const notifications = screen.getByRole('button',{name:'邮件通知'});
 const data = screen.getByRole('button',{name:'数据与维护'});
 expect(editor.compareDocumentPosition(notifications) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
 expect(notifications.compareDocumentPosition(data) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
 fireEvent.click(notifications);
 expect(screen.getByRole('heading',{level:1,name:'邮件通知'})).toBeVisible();
 expect(document.querySelector('#settings-notifications')).not.toBeNull();
 expect(screen.getByText('未配置')).toBeVisible();
 expect(screen.getByRole('link',{name:/配置说明/})).toHaveAttribute('href',expect.stringContaining('/docs/configuration.md#邮件通知'));
 expect(screen.getByRole('button',{name:'发送测试邮件'})).toBeDisabled();
});

it('shows enabled notification status, recipients, rules, and test email success', async () => {
 show({enabled:true,recipients:['m***@qq.com']});
 fireEvent.click(screen.getByRole('button',{name:'邮件通知'}));
 expect(screen.getByText('已开启')).toBeVisible();
 expect(screen.getByText('m***@qq.com')).toBeVisible();
 expect(screen.getByText('任务在截止日期当天 9:00 汇总提醒；日程按每条日程的提醒设置发送。')).toBeVisible();
 let resolve!: (response: Response) => void;
 const fetchMock = vi.fn(() => new Promise<Response>(r => { resolve = r; }));
 vi.stubGlobal('fetch', fetchMock);
 fireEvent.click(screen.getByRole('button',{name:'发送测试邮件'}));
 expect(fetchMock).toHaveBeenCalledWith('/api/v1/notifications/test', expect.objectContaining({method:'POST'}));
 expect(screen.getByRole('button',{name:'正在发送…'})).toBeDisabled();
 resolve(new Response(JSON.stringify({status:'sent'}),{status:200}));
 await waitFor(() => expect(screen.getByText('已发送，请检查收件箱（含垃圾邮件）。')).toBeVisible());
 expect(screen.getByRole('button',{name:'发送测试邮件'})).toBeEnabled();
 vi.unstubAllGlobals();
});

it('shows rate limit and SMTP failure messages for test email', async () => {
 show({enabled:true,recipients:['m***@qq.com']});
 fireEvent.click(screen.getByRole('button',{name:'邮件通知'}));
 const button = screen.getByRole('button',{name:'发送测试邮件'});
 vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({error:{code:'rate_limited',message:'请稍后再试（30 秒内只能发送一次）'}}),{status:429})));
 fireEvent.click(button);
 await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('请稍后再试（30 秒内只能发送一次）。'));
 vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({error:{code:'smtp_auth',message:'SMTP 认证失败，请检查用户名和授权码'}}),{status:502})));
 fireEvent.click(button);
 await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('SMTP 认证失败，请检查用户名和授权码'));
 vi.unstubAllGlobals();
});
