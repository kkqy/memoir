-- 全站共用一份访谈服务设置。首次在后台保存前，文字和语音服务均未启用。
CREATE TABLE IF NOT EXISTS interview_services (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    llm_protocol text NOT NULL,
    llm_base_url text NOT NULL,
    llm_model text NOT NULL,
    llm_api_key text NOT NULL,
    dashscope_api_key text NOT NULL,
    speech_ws_url text NOT NULL,
    asr_model text NOT NULL,
    asr_silence_ms integer NOT NULL,
    tts_model text NOT NULL,
    tts_voice text NOT NULL
);
ALTER TABLE interview_services ADD COLUMN IF NOT EXISTS llm_reasoning_effort text NOT NULL DEFAULT '';
-- 只保存管理员改过的提示词，其他场景随版本使用内置文案。
ALTER TABLE interview_services ADD COLUMN IF NOT EXISTS llm_prompts jsonb NOT NULL DEFAULT '{}';

-- 试访码只保存摘要，管理员不能在后台翻阅口述、照片和书稿。
CREATE TABLE IF NOT EXISTS narrators (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    alias text NOT NULL CHECK (char_length(alias) BETWEEN 1 AND 48),
    access_hash bytea NOT NULL UNIQUE,
    active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS books (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    narrator_id bigint NOT NULL REFERENCES narrators,
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 100),
    notes text NOT NULL DEFAULT '',
    draft text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

-- 本人改过或移出往事后，先前复述过旧说法的回复不再参与接话。
ALTER TABLE books ADD COLUMN IF NOT EXISTS last_review timestamptz NOT NULL DEFAULT '-infinity';
-- 待采用的设计和现稿分开。只存风格、选中照片的关联和文本指纹，不另存建议稿。
ALTER TABLE books ADD COLUMN IF NOT EXISTS design jsonb NOT NULL DEFAULT '{}';
ALTER TABLE books ADD COLUMN IF NOT EXISTS proposed_design jsonb NOT NULL DEFAULT '{}';

-- 邀请讲述者时创建回忆录，同一讲述者只能拥有一本。
CREATE UNIQUE INDEX IF NOT EXISTS one_memoir_per_narrator ON books(narrator_id);

-- 试访阶段随原文保存缩小后的照片。音频仅用于识别，不保留原声。
CREATE TABLE IF NOT EXISTS entries (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    book_id bigint NOT NULL REFERENCES books,
    kind text NOT NULL CHECK (kind IN ('text', 'voice', 'photo', 'question')),
    body text NOT NULL,
    photo bytea,
    selected boolean NOT NULL DEFAULT false,
    -- 允许只摘录原话的一部分，保留更正前的访谈原文。
    excerpt text,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((kind = 'photo') = (photo IS NOT NULL)),
    CHECK (NOT selected OR kind <> 'question')
);
CREATE INDEX IF NOT EXISTS entries_by_book ON entries(book_id, id);

-- 保留最初输入。校对只影响聊天和往事，已经选好的入书摘录由本人单独修改。
ALTER TABLE entries ADD COLUMN IF NOT EXISTS corrected text;
-- 只有已经送达的核对问题才会关联待澄清的原话。
ALTER TABLE entries ADD COLUMN IF NOT EXISTS clarifies bigint REFERENCES entries(id);

-- 一条往事可以追溯到讲述者的原话。重复提及和后来的更正通过 related 关联旧说法。
CREATE TABLE IF NOT EXISTS memories (
    source bigint PRIMARY KEY REFERENCES entries(id),
    book_id bigint NOT NULL REFERENCES books(id),
    body text NOT NULL,
    event_year integer NOT NULL DEFAULT 0,
    birth_year integer NOT NULL DEFAULT 0,
    state text NOT NULL CHECK (state IN ('recorded','pending','confirmed','repeat','replaced','excluded')),
    concern text NOT NULL DEFAULT '',
    related bigint REFERENCES entries(id)
);
CREATE INDEX IF NOT EXISTS memories_by_book ON memories(book_id, state, source);

-- 每本书有一份按讲述顺序追加的记忆文档。每条只记录本次新增的事实。
-- 补充旧话题时引用第一条的来源，移出或更正后不再沿用旧话题。
ALTER TABLE memories ADD COLUMN IF NOT EXISTS summary text NOT NULL DEFAULT '';
ALTER TABLE memories ADD COLUMN IF NOT EXISTS topic text NOT NULL DEFAULT '';
ALTER TABLE memories ADD COLUMN IF NOT EXISTS topic_source bigint REFERENCES entries(id);
