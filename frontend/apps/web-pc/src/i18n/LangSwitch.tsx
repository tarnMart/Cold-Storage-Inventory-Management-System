import { Dropdown } from 'antd';
import { GlobalOutlined } from '@ant-design/icons';
import { lang, setLang, type Lang } from '.';

const LANGS: { key: Lang; label: string }[] = [{ key: 'zh', label: '简体中文' }, { key: 'en', label: 'English' }];

/** 语言切换（切换后整页刷新） */
export function LangSwitch({ color }: { color?: string }) {
  return (
    <Dropdown menu={{ selectedKeys: [lang], items: LANGS.map((l) => ({ key: l.key, label: l.label })), onClick: (e) => e.key !== lang && setLang(e.key as Lang) }}>
      <span style={{ cursor: 'pointer', display: 'inline-flex', alignItems: 'center', gap: 6, color }} aria-label="Language">
        <GlobalOutlined />{LANGS.find((l) => l.key === lang)?.label}
      </span>
    </Dropdown>
  );
}
