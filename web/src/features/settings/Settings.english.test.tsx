import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {afterEach, beforeEach, expect, it, vi} from 'vitest';
import {QueryClient, QueryClientProvider} from '@tanstack/react-query';
import {SettingsPage, type DesktopConnection, type NotificationSettings} from './Settings';
import {defaultSettings, readSettings, resetPreferences} from './preferences';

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

function show(notifications?: Partial<NotificationSettings>, opts?: {desktop?: boolean; connection?: DesktopConnection}) {
 const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity}}});
 client.setQueryData(['config'],{timezone:'UTC',version:'test',...(opts?.desktop?{desktop:true}:{})});
 client.setQueryData(['notifications-settings'],{...defaultNotificationSettings,...notifications});
 if(opts?.connection){
  client.setQueryData(['desktop-connection'],opts.connection);
 }
 render(<QueryClientProvider client={client}><SettingsPage/></QueryClientProvider>);
}
function preferencesFile(settings:Record<string,unknown>) {
 const file=new File(['preferences'],'preferences.json',{type:'application/json'});
 Object.defineProperty(file,'text',{value:async()=>JSON.stringify({format:'nestory-preferences',version:1,settings})});
 return file;
}
beforeEach(()=>{vi.restoreAllMocks();vi.unstubAllGlobals();resetPreferences();});
afterEach(()=>{vi.restoreAllMocks();vi.unstubAllGlobals();resetPreferences();});
it('switches labels immediately, persists language, and opens matching English guides',()=>{
 show();
 fireEvent.change(screen.getByLabelText('语言'),{target:{value:'en'}});
 expect(readSettings().language).toBe('en');
 expect(document.documentElement.lang).toBe('en');
 expect(screen.getByRole('heading',{level:1,name:'General'})).toBeVisible();
 expect(screen.getByLabelText('Language')).toHaveValue('en');
 expect(screen.getByRole('option',{name:'简体中文'})).toBeInTheDocument();
 fireEvent.click(screen.getByRole('button',{name:'About'}));
 expect(screen.getByRole('link',{name:/User guide/})).toHaveAttribute('href',expect.stringContaining('/README.md'));
 fireEvent.click(screen.getByRole('button',{name:'Data and maintenance'}));
 expect(screen.getByRole('link',{name:/Data migration guide/})).toHaveAttribute('href',expect.stringContaining('/docs/operations.en.md'));
 fireEvent.click(screen.getByRole('button',{name:'General'}));
 fireEvent.change(screen.getByLabelText('Language'),{target:{value:'zh-CN'}});
 expect(screen.getByRole('heading',{level:1,name:'通用'})).toBeVisible();
});
it('accepts legacy settings without language but rejects provided invalid language and other missing fields',async()=>{
 show();
 fireEvent.change(screen.getByLabelText('语言'),{target:{value:'en'}});
 fireEvent.click(screen.getByRole('button',{name:'Data and maintenance'}));
 const {language:_language,...legacy}=defaultSettings;
 fireEvent.change(screen.getByLabelText('Personal settings file'),{target:{files:[preferencesFile({...legacy,theme:'dark'})]}});
 await waitFor(()=>expect(readSettings().theme).toBe('dark'));
 expect(readSettings().language).toBe('zh-CN');
 expect(screen.getByText('个人设置已导入并生效。')).toBeVisible();
 fireEvent.change(screen.getByLabelText('个人设置文件'),{target:{files:[preferencesFile({...defaultSettings,language:'fr'})]}});
 await waitFor(()=>expect(screen.getByRole('alert')).toHaveTextContent('设置文件包含无效或缺失的选项'));
 const {theme:_theme,...missingTheme}=legacy;
 fireEvent.change(screen.getByLabelText('个人设置文件'),{target:{files:[preferencesFile(missingTheme)]}});
 await waitFor(()=>expect(screen.getByRole('alert')).toHaveTextContent('设置文件包含无效或缺失的选项'));
 expect(readSettings().theme).toBe('dark');
});
it('renders invalid and oversized preference import errors in English',async()=>{
 show();
 fireEvent.change(screen.getByLabelText('语言'),{target:{value:'en'}});
 fireEvent.click(screen.getByRole('button',{name:'Data and maintenance'}));
 fireEvent.change(screen.getByLabelText('Personal settings file'),{target:{files:[preferencesFile({...defaultSettings,language:'fr'})]}});
 await waitFor(()=>expect(screen.getByRole('alert')).toHaveTextContent('The settings file has invalid or missing options. Export it again.'));
 expect(readSettings().language).toBe('en');
 const oversized=new File(['x'.repeat(65537)],'preferences.json',{type:'application/json'});
 fireEvent.change(screen.getByLabelText('Personal settings file'),{target:{files:[oversized]}});
 await waitFor(()=>expect(screen.getByRole('alert')).toHaveTextContent('This settings file is too large. Choose a settings JSON exported by Nestory.'));
 expect(readSettings().language).toBe('en');
});

it('renders unconfigured email notification settings in English', () => {
 show();
 fireEvent.change(screen.getByLabelText('语言'),{target:{value:'en'}});
 fireEvent.click(screen.getByRole('button',{name:'Email notifications'}));
 expect(screen.getByRole('heading',{level:1,name:'Email notifications'})).toBeVisible();
 expect(screen.getByText('Not configured')).toBeVisible();
 expect(screen.getByRole('link',{name:/Configuration guide/})).toHaveAttribute('href',expect.stringContaining('/docs/configuration.md#'));
 expect(screen.getByRole('button',{name:'Save settings'})).toBeEnabled();
 expect(screen.getByRole('button',{name:'Send test email'})).toBeDisabled();
});

it('renders configured email notification settings with saved password hint in English', () => {
 show({
  enabled: true,
  smtp_host: 'smtp.qq.com',
  smtp_port: 465,
  smtp_security: 'tls',
  smtp_username: 'me@qq.com',
  password_set: true,
  smtp_from: 'me@qq.com',
  notify_to: 'me@qq.com',
 });
 fireEvent.change(screen.getByLabelText('语言'),{target:{value:'en'}});
 fireEvent.click(screen.getByRole('button',{name:'Email notifications'}));
 expect(screen.getByText('Enabled')).toBeVisible();
 expect(screen.getByLabelText(/Password \/ App password/)).toHaveAttribute('placeholder','Saved; leave blank to keep unchanged');
 expect(screen.getByRole('button',{name:'Clear password'})).toBeVisible();
 expect(screen.getByRole('button',{name:'Send test email'})).toBeEnabled();
});

it('renders independent English error messages for desktop remote connection tests', async () => {
 const fallback = 'The operation could not be completed. Please check your input and try again.';
 const serverErrors = [
  {
   status: 401,
   code: 'unauthorized',
   message: '远程服务器需要有效的访问密钥',
   expected: 'The remote server requires a valid access token.',
  },
  {
   status: 502,
   code: 'upstream_error',
   message: '无法连接到远程 Nestory 服务器，请检查地址与网络',
   expected: 'Could not connect to the remote Nestory server. Check the URL and network.',
  },
  {
   status: 502,
   code: 'upstream_error',
   message: '远程服务器返回异常状态码 502',
   expected: 'The remote server returned unexpected status code 502.',
  },
  {
   status: 502,
   code: 'upstream_error',
   message: '远程服务器配置接口返回异常状态码 503',
   expected: 'The remote server configuration endpoint returned unexpected status code 503.',
  },
 ];
 let attempt = 0;
 const fetchMock = vi.fn().mockImplementation((url: string, init?: RequestInit) => {
  if (url === '/api/v1/desktop/connection/test' && init?.method === 'POST') {
   const current = serverErrors[attempt++];
   return Promise.resolve(
    new Response(
     JSON.stringify({error: {code: current.code, message: current.message}}),
     {status: current.status, headers: {'Content-Type': 'application/json'}},
    ),
   );
  }
  return Promise.resolve(new Response(JSON.stringify({}), {status: 200}));
 });
 vi.stubGlobal('fetch', fetchMock);

 show(undefined, {
  desktop: true,
  connection: {
   mode: 'remote',
   data_dir: '/Users/test/Library/Application Support/Nestory',
   backups_dir: '/Users/test/Library/Application Support/Nestory/backups',
   remote_url: 'https://remote.nestory.example',
   has_token: true,
  },
 });

 fireEvent.change(screen.getByLabelText('语言'), {target: {value: 'en'}});
 fireEvent.click(screen.getByRole('button', {name: 'Desktop connection'}));
 expect(screen.getByRole('heading', {level: 1, name: 'Desktop connection'})).toBeVisible();

 for (const item of serverErrors) {
  fireEvent.click(screen.getByRole('button', {name: 'Test connection'}));
  await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(item.expected));
  const alertText = screen.getByRole('alert').textContent ?? '';
  expect(alertText).not.toBe(fallback);
  expect(alertText).not.toMatch(/[\u3400-\u9fff]/);
 }
});
