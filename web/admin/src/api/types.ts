export interface UserInfo {
  id: number;
  login: string;
  email: string;
  display_name: string;
  roles?: string[];
}

export interface SliceVMStats {
  cas_path?: string;
  endpoint?: string;
  last_duration_us?: number;
  last_fuel_used?: number;
  fuel_limit?: number;
  memory_bytes?: number;
  active_plugins?: number;
  [key: string]: unknown;
}

export interface AdminMenuItem {
  module_slug: string;
  module_name: string;
  parent_slug: string;
  title: string;
  menu_title: string;
  capability: string;
  slug: string;
  icon?: string;
  position: number;
  hook_suffix?: string;
  has_callback: boolean;
}

export interface AdminMenuGroup {
  slug: string;
  title: string;
  menu_title: string;
  module_slug: string;
  module_name: string;
  parent_file: string;
  icon?: string;
  position: number;
  url: string;
  has_page: boolean;
  children: AdminMenuItem[];
}

export interface CustomPostTypeSummary {
  name: string;
  label: string;
  singular_name?: string;
  public: boolean;
  show_ui: boolean;
  show_in_menu: boolean;
  menu_parent?: string;
  count: number;
}

export interface AdminNavNode {
  id: string;
  slug: string;
  label: string;
  title?: string;
  kind: 'core' | 'cpt' | 'plugin' | string;
  section: 'core' | 'extensions' | 'system' | string;
  position: number;
  icon?: string;
  module_slug?: string;
  module_name?: string;
  parent_file?: string;
  url?: string;
  badge_count?: number;
  has_page: boolean;
  children?: AdminNavNode[];
}

export interface VersionInfo {
  version: string;
  tag: string;
  commit: string;
  build_date: string;
  go_version: string;
  platform: string;
}

export interface BootstrapData {
  nonce: string;
  user: UserInfo;
  site_name: string;
  site_desc: string;
  site_url: string;
  oracle_url: string;
  active_theme: string;
  active_plugins: string[];
  shortcodes: string[];
  rest_namespaces: string[];
  dolly_quote: string;
  slicevm?: SliceVMStats;
  admin_menus?: AdminMenuItem[];
  menu_groups?: AdminMenuGroup[];
  custom_post_types?: CustomPostTypeSummary[];
  admin_nav?: AdminNavNode[];
  object_cache?: {
    backend: string;
    entries: number;
    hits: number;
    misses: number;
    hit_ratio: number;
  };
  page_cache?: {
    enabled: boolean;
    ttl_seconds: number;
    backend: string;
    hits: number;
    misses: number;
    bypasses: number;
    purges: number;
  };
  counts: {
    posts: number;
    pages: number;
    comments: number;
    media: number;
  };
  version?: VersionInfo;
  ai_configured: boolean;
}

export interface PostItem {
  id: number;
  title: string;
  slug: string;
  content: string;
  excerpt: string;
  status: 'publish' | 'draft' | 'pending' | 'private' | 'trash' | string;
  post_type: 'post' | 'page' | string;
  date: string;
  modified: string;
  url: string;
  meta: {
    article_subtitle?: string;
    reading_minutes?: string;
    [key: string]: string | undefined;
  };
}

export interface RevisionItem {
  ID: number;
  post_title: string;
  post_content: string;
  post_date: string;
  post_name: string;
}

export interface CommentItem {
  comment_ID: number;
  comment_post_ID: number;
  comment_author: string;
  comment_author_email: string;
  comment_date: string;
  comment_content: string;
  comment_approved: string;
}

export interface MediaItem {
  id: number;
  title: string;
  url: string;
  mime_type: string;
  filename: string;
  width?: number;
  height?: number;
  date: string;
  alt_text?: string;
}

export interface ThemeItem {
  slug: string;
  name: string;
  parent: string;
  active: boolean;
  screenshot?: string;
}

export interface FSETemplateItem {
  slug: string;
  title: string;
  kind: 'wp_template' | 'wp_template_part' | string;
  source: 'theme' | 'custom' | string;
  has_override: boolean;
  content: string;
  theme_default?: string;
}

export interface FSEState {
  active_theme: string;
  is_block_theme: boolean;
  templates: FSETemplateItem[];
  parts: FSETemplateItem[];
  theme_json?: Record<string, unknown>;
  global_styles?: Record<string, unknown>;
}

export interface PluginItem {
  file: string;
  slug: string;
  name: string;
  version: string;
  category: string;
  description: string;
  active: boolean;
  sandbox: string;
}

export interface ModuleOCap {
  allow_net: string[];
  fuel_limit: number;
  memory_mb: number;
  allow_db_write: boolean;
  allow_mail: boolean;
}

export interface SandboxTelemetry {
  slug: string;
  kind: 'plugin' | 'theme' | string;
  name: string;
  version?: string;
  entry_file?: string;
  status: 'warm' | 'stopped' | 'error' | string;
  active: boolean;
  warm_ready: boolean;
  boot_ms: number;
  last_isolate_us: number;
  avg_isolate_us: number;
  last_fuel_used: number;
  total_calls: number;
  cas_bytes: number;
  cas_sha256: string;
  ts_files: number;
  shortcodes?: string[];
  rest_namespaces?: string[];
  exported_functions: number;
  ocap: ModuleOCap;
  error?: string;
}

export interface ModuleSourceView {
  kind: string;
  slug: string;
  manifest: Record<string, unknown>;
  files: string[];
  selected: string;
  code: string;
}

export interface UserRow {
  ID: number;
  user_login: string;
  display_name: string;
  user_email: string;
  user_registered: string;
  role?: string;
  roles?: string[];
}

export interface SettingsData {
  blogname: string;
  blogdescription: string;
  permalink_structure: string;
  posts_per_page: string;
  ai_provider?: string;
  ai_base_url: string;
  ai_model: string;
  ai_api_key_set: boolean;
}

export interface TraceItem {
  Timestamp?: string;
  Method?: string;
  Path?: string;
  Status?: number;
  DurationMs?: number;
  HooksFired?: number;
  SQLQueries?: number;
  [key: string]: unknown;
}

export type AgentMode = 'importer' | 'editor' | 'admin' | 'developer';

export interface ToolTrace {
  tool: string;
  status: 'ok' | 'pending_approval' | 'blocked' | 'error' | string;
  summary: string;
  data?: unknown;
}

export interface PendingApproval {
  id: string;
  user_id: number;
  mode: AgentMode;
  tool: string;
  title: string;
  description: string;
  before?: unknown;
  after?: unknown;
  created_at: string;
}

export interface AgentChatResponse {
  mode: AgentMode;
  session_id?: string;
  reply: string;
  provider: string;
  tools_used?: ToolTrace[];
  approvals?: PendingApproval[];
}

export interface HarnessInfo {
  id: string;
  name: string;
  kind: 'native' | 'acp' | string;
  available: boolean;
  command?: string;
  args?: string[];
  description: string;
}

export interface AgentHarnessesResponse {
  harnesses: HarnessInfo[];
  mcp_endpoint: string;
  mcp_stdio: {
    command: string;
    args: string[];
    env: Record<string, string>;
  };
}

export interface AgentStreamEvent {
  type: 'session' | 'token' | 'tool_start' | 'tool_done' | 'test_result' | 'approval_required' | 'done' | 'error';
  session_id?: string;
  provider?: string;
  delta?: string;
  tool?: ToolTrace;
  approval?: PendingApproval;
  result?: AgentChatResponse;
  error?: string;
}

export interface SecurityAuditEvent {
  timestamp: string;
  event_type: string;
  plugin_slug: string;
  capability: string;
  target?: string;
  action: string;
  detail: string;
}

export interface AuditEntry {
  timestamp: string;
  user_login: string;
  mode: AgentMode;
  tool: string;
  outcome: string;
  summary: string;
}
