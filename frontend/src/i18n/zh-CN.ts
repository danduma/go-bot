import { chinese } from './chinese.ts'
import mobileAliases from './mobile-aliases.json' with { type: 'json' }
import mobileNotices from './mobile-notices.json' with { type: 'json' }
import connections from './connections-zh-CN.json' with { type: 'json' }
import nativeChinese from './native-zh-CN.json' with { type: 'json' }

const dictionary: Readonly<Record<string, string>> = {
  ...Object.fromEntries(Object.entries(mobileAliases).map(([zh, en]) => [en, zh])),
  ...connections, ...chinese, ...mobileNotices, ...nativeChinese,
  'Save': '保存', '{count} tool calls': '{count} 次工具调用',
  'days': '天', 'Every {count} {unit}': '每 {count} {unit}',
  'Could not load desktop settings.': '无法读取桌面设置。',
  'Complete authorization with the service in your browser, then return here.': '请在浏览器中完成服务授权，再回到这里。',
}
export default dictionary
