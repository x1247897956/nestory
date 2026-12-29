import {afterEach,expect,it} from 'vitest';
import {setLanguage} from './language';
import {t,translateError} from './index';
afterEach(()=>setLanguage('zh-CN'));
it('preserves exact validation limits and recovery instructions in English errors',()=>{
 setLanguage('en');
 expect(translateError('正文超过 2 MiB，请缩减内容或拆分为多篇笔记；草稿未丢弃')).toBe('The body exceeds 2 MiB. Reduce the content or split it into multiple notes. Your draft has been preserved.');
 expect(translateError('无法保存创建请求的恢复信息，请恢复浏览器存储后重试。')).toBe('Could not save recovery information for the creation request. Restore browser storage access and try again.');
 expect(translateError('属性名称须为1–80个字符')).toBe('Property names must contain 1–80 characters.');
});
it('recursively translates error context while preserving a server-provided batch identifier',()=>{
 setLanguage('en');
 expect(translateError('阶段更新失败，请重试：父任务调整失败：请先恢复仍在回收站的父对象，所需批次：备份草稿-007')).toBe('Failed to update stage. Please retry: Failed to change parent task: Restore the parent object from the trash first. Required batch: 备份草稿-007');
 expect(translateError('上传失败：附件超过上传大小限制')).toBe('Upload failed: The attachment exceeds the upload size limit.');
 expect(translateError('正文加载失败，原始内容未修改：属性名称须为1–80个字符')).toBe('Content could not load. Original content retained: Property names must contain 1–80 characters.');
});
it('keeps Chinese source errors intact and uses a clear English fallback for unknown Chinese errors',()=>{
 const source='阶段更新失败，请重试：未知错误：用户资料';
 expect(translateError(source)).toBe(source);
 setLanguage('en');
 expect(translateError('无法识别的新错误','conflict')).toBe('This item changed. Refresh and try again.');
 expect(translateError('Network request failed')).toBe('Network request failed');
 expect(t('请先恢复仍在回收站的父对象，所需批次：{batch}',{batch:'项目-123'})).toBe('Restore the parent object from the trash first. Required batch: 项目-123');
});
it('translates desktop gateway and remote connection test errors to independent English messages',()=>{
 setLanguage('en');
 const fallback='The operation could not be completed. Please check your input and try again.';
 const cases:[string,string][]=[
  ['无法连接到远程 Nestory 服务器，请检查地址与网络','Could not connect to the remote Nestory server. Check the URL and network.'],
  ['远程服务器返回的鉴权状态无效','The remote server returned an invalid authentication status.'],
  ['远程服务器需要有效的访问密钥','The remote server requires a valid access token.'],
  ['远程服务器返回异常状态码 502','The remote server returned unexpected status code 502.'],
  ['无法读取远程 Nestory 配置','Could not load remote Nestory configuration.'],
  ['访问密钥无效或已过期','Invalid or expired access token.'],
  ['远程服务器配置接口返回异常状态码 503','The remote server configuration endpoint returned unexpected status code 503.'],
  ['目标地址不是有效的 Nestory 服务器','The target URL is not a valid Nestory server.'],
  ['请填写远程服务器地址','Remote server URL is required.'],
  ['远程服务器地址必须为有效的 http:// 或 https:// URL','Remote server URL must be a valid http:// or https:// URL.'],
  ['远程服务器主机名无效','Invalid remote server hostname.'],
  ['连接模式必须为 local 或 remote','Connection mode must be local or remote.'],
  ['桌面网关已关闭','The desktop gateway is closed.'],
  ['后端服务未就绪','The backend service is not ready.'],
  ['无法连接到远程 Nestory 服务器','Could not connect to the remote Nestory server.'],
 ];
 const outputs=new Set<string>();
 for(const [source,expected] of cases){
  const actual=translateError(source);
  expect(actual,source).toBe(expected);
  expect(actual,source).not.toBe(fallback);
  expect(actual,source).not.toMatch(/[\u3400-\u9fff]/);
  outputs.add(actual);
 }
 expect(outputs.size).toBe(cases.length);
});
