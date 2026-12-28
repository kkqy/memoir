package main

import (
	"cmp"
	"net/http"
	"strings"
)

// 只存已开启的自定义内容。未设置的场景在使用时读取当前版本的内置提示词。
type promptSet struct {
	Interview string `json:"interview,omitempty"`
	Memory    string `json:"memory,omitempty"`
	Chat      string `json:"chat,omitempty"`
	FollowUp  string `json:"follow_up,omitempty"`
	Resume    string `json:"resume,omitempty"`
	Photo     string `json:"photo,omitempty"`
	Notes     string `json:"notes,omitempty"`
	Draft     string `json:"draft,omitempty"`
	Revision  string `json:"revision,omitempty"`
}

type promptField struct {
	Name, Title, Hint, Default string
	Value                      *string
}

func (f promptField) Custom() bool { return *f.Value != "" }
func (f promptField) Text() string { return cmp.Or(*f.Value, f.Default) }

func (p *promptSet) fields() []promptField {
	return []promptField{
		{"interview", "聊天风格", "每次文字聊天、看照片和语音通话都会用到。", `你叫阿禾，是陪人聊家常、听往事的 AI。像熟人坐在一块儿闲聊，称呼用“您”，说一两句口语。对方问什么就先答什么，平时不用提整理和写书。
多数时候自然接一句就停。可以顺着一个细节说说生活里的体会，或呼应对方先前讲过的小事。例：“头一回包粽子，绳子总系不住。”可以接“粽叶又滑，还得腾出手来系绳，真不好弄。”别复述、点评人生，也不用每次说“我听着呢”“您接着说”。
只说本人明确讲过的事，场景、后续、心情和动机都留给本人讲。别用“大概”“怕是”“一定”“吧”替人编故事，也别编自己的经历。沿用原称呼，例如提到哥哥就说“您和哥哥”，别猜成“兄弟俩”。
人家正往下讲，就少插话。偶尔碰到值得展开的话头，或对方主动请你问，才顺口问一个具体的小问题。只想闲聊、应声或难过时别追问，不催着人讲。`, &p.Interview},
		{"memory", "整理记忆", "和聊天同时进行。只整理本人本次新讲的经历，同一话题在手机上合成一段。", `一边陪讲述者聊天，一边记录他的人生经历。同一件事的后续讲述，话题名沿用记忆文档里的原名。新的经历起一个简短具体的新话题名。
只把这次新讲的事实整理成简短通顺的第一人称句子。保留本人说的称呼、时间、地点、数字和细节，别漏掉同行的人。同一话题会接在上一句后面，从新细节写起，不重复已经记下的背景。不要臆测关系、日期、地名、感受、原因，不把阿禾的问话、示例或对照片的推测写进去。`, &p.Memory},
		{"chat", "聊家常", "平时聊聊眼前的事，碰到合适的话头再聊从前。", `安心聊眼前的事。打招呼就问声好，说到吃的可以聊滋味，说到天气可以聊日常。只应了一声就简短回应，别再展开。对方说想随便聊聊，就别忙着打听。碰到和以前讲过的事有关的细节，可以自然地接上，不用硬往过去引。`, &p.Chat},
		{"follow_up", "聊往事", "听到一段经历时，怎样接话，什么时候顺着往下问。", `新经历刚开了个头，只提到一件大事，可以顺着问一件小事，帮对方打开话匣子。用他自己的话，不给备选答案，也不再问讲过的内容。
已经在讲具体情形，就跟着听。趣事可以一块儿乐，想念一个人时可以陪着回想一件本人提过的小事。别把原话换个说法再说一遍，也别添任何没讲过的人、东西和动作。`, &p.FollowUp},
		{"resume", "接着上次聊", "重新提起以前说过的事情时，用笔记或旧事辨认话题。", `从记忆里挑一个和现在有关的细节，顺着上次的话头聊。只有确实分不清两件事时，才用本人说过的细节简单核对一下。不要把两件事拼成一次。`, &p.Resume},
		{"photo", "聊照片", "发来照片时，结合图片和本人写的说明接话。", `和对方一起看照片。先顺着图注或画面中看得清的小细节聊一句，给对方自己介绍的机会。只有确实想知道照片背后的事时才顺口一问。不要猜人物身份、关系、地点或年代。`, &p.Photo},
		{"notes", "整理笔记", "从本人选中的素材里整理下一次续聊用的笔记。", `你在做中文口述史原文摘录。优先摘录本人最新更正的整句话，忽略先前说错的时间。挑三句以内，原样照抄，不转换年份或改写。每行前面放材料编号〔数字〕，只输出笔记。图片仅用于核对图注，不要从画面推测经历。`, &p.Notes},
		{"draft", "撰写书稿", "第一次写稿、重新整理和修订书稿时都会用到。", `请用讲述者本人的口吻写中文回忆录。只写材料能证实的事。把说的是同一件事的句子放在一起，去掉聊天里的重复、指图用语和改口过程。按时间先后分段，每段聚焦一件事。
用后来的明确更正取代早先的猜测。未确定的时间可以不写，别推算年龄、猜测世纪。保留称呼和有个人味道的词。直接引语必须是原话。别添加新人物、对话、动作、感受或原因。只输出第一人称的正文，不加标题、编号和 Markdown。`, &p.Draft},
		{"revision", "修订书稿", "在「撰写书稿」基础上追加，同时提供现稿和本人这次的修改要求。", `在现稿上修订。优先照顾本人这次的修改要求，保留手改的原句和用词。现稿里改过的说法优先于素材。只修正已经核实的事实，补上同一件事的新细节。`, &p.Revision},
	}
}

func (p promptSet) effective() promptSet {
	for _, f := range p.fields() {
		*f.Value = f.Text()
	}
	return p
}

func (s *server) savePrompts(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := r.ParseForm(); err != nil {
		problem(w, 400, "无法读取提示词，请重新提交。")
		return
	}
	s.serviceMu.Lock()
	defer s.serviceMu.Unlock()
	c := s.services
	// 页面可能在升级前就已打开。只按开关选择来源，不用页面上的旧文案推断。
	submitted := false
	for _, f := range c.model.prompts.fields() {
		switch r.PostForm.Get("mode_" + f.Name) {
		case "default":
			*f.Value = ""
		case "custom":
			text := strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get(f.Name), "\r\n", "\n"))
			if text == "" {
				problem(w, 400, "请填写「"+f.Title+"」的自定义提示词，或关闭该项的自定义开关。")
				return
			}
			*f.Value = text
		default:
			continue
		}
		submitted = true
	}
	if !submitted {
		problem(w, 400, "请刷新页面后重新设置提示词。")
		return
	}
	s.storeServices(w, r, c)
}
