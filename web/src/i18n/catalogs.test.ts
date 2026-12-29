import {afterEach,expect,it} from 'vitest';
import {englishMessages,t} from './index';
import {setLanguage} from './language';
afterEach(()=>setLanguage('zh-CN'));
const parameters=(value:string)=>[...value.matchAll(/\{(\w+)\}/g)].map(match=>match[1]).sort();
it('keeps every catalog interpolation parameter and English system text valid',()=>{
 for(const [source,translation] of Object.entries(englishMessages)){
  const variants=typeof translation==='string'?[translation]:Object.values(translation);
  for(const value of variants){
   expect(parameters(value),source).toEqual(parameters(source));
   if(source!=='简体中文')expect(value,source).not.toMatch(/[\u3400-\u9fff]/);
  }
 }
});
it('interpolates user names literally without translating or expanding their content',()=>{
 setLanguage('en');
 expect(t('选择 {title}',{title:'设置 $& {count}'})).toBe('Choose 设置 $& {count}');
 expect(t('任务')).toBe('Tasks');expect(t('项目')).toBe('Projects');
});
it('provides English translations for email notification settings and event reminders',()=>{
 setLanguage('en');
 for(const key of [
  '邮件通知','状态概览','启用邮件通知','当前配置状态','已开启','已配置（未启用）','未配置',
  'SMTP 服务器配置','SMTP 主机','SMTP 端口','加密方式','用户名','密码 / 授权码',
  '已保存，留空保持不变','清除密码','发件人','收件人','应用访问地址','保存配置',
  '测试邮件','发送测试邮件','配置说明',
  '提醒','不提醒','日程开始时','15 分钟前','30 分钟前','1 小时前','6 小时前','1 天前','3 天前',
 ]){
  expect(englishMessages[key],key).toBeTruthy();
  expect(t(key),key).not.toMatch(/[\u3400-\u9fff]/);
 }
});
it('provides English translations for access unlock, command palette, auto-backup, desktop mode, and event reminders',()=>{
 setLanguage('en');
 for(const key of [
  '解锁 Nestory','访问密钥','解锁工作空间','访问密钥无效','切换到本机离线模式',
  '打开命令面板','命令面板','搜索结果','快速新建','快速跳转','新建任务','新建笔记','新建日程',
  '自动定时备份','启用自动定时备份','保留份数','立即创建快照','打开备份文件夹','历史快照',
  '桌面连接','本机离线模式','远程 Nestory 服务器','打开数据文件夹','测试连接','保存并切换',
  '日程提醒','即将开始',
 ]){
  expect(englishMessages[key],key).toBeTruthy();
  expect(t(key),key).not.toMatch(/[\u3400-\u9fff]/);
 }
});
it('provides independent English translations for desktop gateway and remote connection test errors',()=>{
 setLanguage('en');
 const fallback='The operation could not be completed. Please check your input and try again.';
 const keys=[
  '无法连接到远程 Nestory 服务器，请检查地址与网络',
  '远程服务器返回的鉴权状态无效',
  '远程服务器需要有效的访问密钥',
  '远程服务器返回异常状态码 {status}',
  '无法读取远程 Nestory 配置',
  '访问密钥无效或已过期',
  '远程服务器配置接口返回异常状态码 {status}',
  '目标地址不是有效的 Nestory 服务器',
  '请填写远程服务器地址',
  '远程服务器地址必须为有效的 http:// 或 https:// URL',
  '远程服务器主机名无效',
  '连接模式必须为 local 或 remote',
  '桌面网关已关闭',
  '后端服务未就绪',
  '无法连接到远程 Nestory 服务器',
 ];
 const rendered=new Set<string>();
 for(const key of keys){
  expect(englishMessages[key],key).toBeTruthy();
  const value=t(key,{status:502});
  expect(value,key).not.toMatch(/[\u3400-\u9fff]/);
  expect(value,key).not.toBe(fallback);
  rendered.add(value);
 }
 expect(rendered.size).toBe(keys.length);
});
