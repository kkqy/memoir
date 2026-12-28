import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';

import 'api.dart';
import 'editor.dart';
import 'style.dart';

// 按原来的时间顺序展示，每段只出现一次。待核对的话仍然可以单独修改。
List<Json> readMemories(Json data) {
  final rows = (data['memories'] as List? ?? []).cast<Json>();
  final originals = {for (final row in rows) row['source']: row};
  final sections = <int, Json>{};
  for (final paragraph in (data['document'] as List? ?? []).cast<Json>()) {
    final sources = (paragraph['sources'] as List).cast<int>();
    final items = [for (final id in sources) originals[id]!];
    if (items.length == 1 && items.first['text'] == paragraph['text']) {
      continue;
    }
    final section = {...paragraph, 'originals': items};
    for (final id in sources) {
      sections[id] = section;
    }
  }
  final shown = <int>{};
  final result = <Json>[];
  for (final item in rows) {
    final section = sections[item['source']];
    if (section == null) {
      result.add(item);
    } else if (shown.add(section['id'])) {
      result.add(section);
    }
  }
  return result;
}

class Manuscript extends StatefulWidget {
  const Manuscript({
    super.key,
    required this.api,
    required this.book,
    required this.entries,
    required this.memories,
    required this.aiEnabled,
    required this.canLayout,
  });

  final MemoirApi api;
  final Json book;
  final List<Json> entries, memories;
  final bool Function() aiEnabled;
  final bool canLayout;

  @override
  State<Manuscript> createState() => _ManuscriptState();
}

class _ManuscriptState extends State<Manuscript> {
  late Json book = widget.book;
  late List<Json> memories = widget.memories;
  late List<Json> entries = widget.entries;
  String get path => '/${book['id']}';
  bool busy = false;
  bool reviewDraft = false;

  Future<void> _run(Future<void> Function() operation) async {
    if (busy) return;
    setState(() => busy = true);
    try {
      await operation();
    } catch (e) {
      if (mounted) tell(context, messageFor(e));
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  Future<void> _rename() async {
    final value = await editTitle(context, current: book['title']);
    if (value == null || !mounted) return;
    await _run(() async {
      final updated = await widget.api.request(
        path,
        method: 'PATCH',
        data: {'title': value},
      );
      if (mounted) setState(() => book = updated);
    });
  }

  Future<(String, String)?> _chooseDraft(bool picked) {
    final source = picked ? '已选素材' : '记下的往事';
    var mode = 'revision';
    var instruction = '';
    return showModalBottomSheet<(String, String)>(
      context: context,
      isScrollControlled: true,
      useSafeArea: true,
      showDragHandle: true,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, update) => SafeArea(
          child: Padding(
            padding: EdgeInsets.fromLTRB(
              18,
              0,
              18,
              MediaQuery.viewInsetsOf(ctx).bottom + 12,
            ),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                Flexible(
                  child: ListView(
                    shrinkWrap: true,
                    padding: const EdgeInsets.only(bottom: 12),
                    children: [
                      Text(
                        '想怎么改这篇书稿？',
                        style: Theme.of(ctx).textTheme.titleLarge,
                      ),
                      const SizedBox(height: 12),
                      SegmentedButton<String>(
                        showSelectedIcon: false,
                        style: SegmentedButton.styleFrom(
                          padding: const EdgeInsets.symmetric(horizontal: 4),
                        ),
                        segments: [
                          const ButtonSegment(
                            value: 'revision',
                            label: Text('修订现稿'),
                          ),
                          const ButtonSegment(
                            value: 'draft',
                            label: Text('重新拟写'),
                          ),
                          if (!picked && widget.canLayout)
                            const ButtonSegment(
                              value: 'layout',
                              label: Text('只排版'),
                            ),
                        ],
                        selected: {mode},
                        onSelectionChanged: (choice) =>
                            update(() => mode = choice.first),
                      ),
                      const SizedBox(height: 12),
                      Text(switch (mode) {
                        'revision' => '会把当前正文和$source交给 AI，尽量保留您改过的说法。',
                        'layout' => '保留全部原文。阿禾会读现稿和已选照片的图注，推荐封面、安排照片。',
                        _ => 'AI 只看$source，重新写一篇。采用之前，现稿不会变。',
                      }),
                      if (mode == 'revision') ...[
                        const SizedBox(height: 18),
                        TextFormField(
                          initialValue: instruction,
                          minLines: 2,
                          maxLines: 3,
                          decoration: const InputDecoration(
                            labelText: '修订要求（可不填）',
                            hintText: '比如，保留“一宿”这个说法。',
                            hintMaxLines: 2,
                            floatingLabelBehavior: FloatingLabelBehavior.always,
                          ),
                          onChanged: (text) => instruction = text,
                        ),
                      ],
                    ],
                  ),
                ),
                Row(
                  mainAxisAlignment: MainAxisAlignment.spaceBetween,
                  children: [
                    TextButton(
                      onPressed: () => Navigator.pop(ctx),
                      child: const Text('取消'),
                    ),
                    Flexible(
                      child: FilledButton(
                        onPressed: () => Navigator.pop(ctx, (
                          mode,
                          mode == 'revision' ? instruction.trim() : '',
                        )),
                        child: Text(mode == 'layout' ? '看看排版建议' : '生成建议稿'),
                      ),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Iterable<Json> get _materials {
    final pending = memories
        .where((m) => m['state'] == 'pending')
        .map((m) => m['source'])
        .toSet();
    return entries.where(
      (e) =>
          e['selected'] == true &&
          e['eligible'] != false &&
          e['kind'] != 'question' &&
          !pending.contains(e['id']),
    );
  }

  Future<bool?> _sources() {
    final selected = _materials.toList();
    return showModalBottomSheet<bool>(
      context: context,
      showDragHandle: true,
      isScrollControlled: true,
      useSafeArea: true,
      builder: (ctx) => SafeArea(
        child: ConstrainedBox(
          constraints: BoxConstraints(
            maxHeight: MediaQuery.sizeOf(ctx).height * .7,
          ),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(22, 0, 12, 8),
                child: Row(
                  children: [
                    Expanded(
                      child: Text(
                        '已选素材',
                        style: Theme.of(ctx).textTheme.titleLarge,
                      ),
                    ),
                    TextButton(
                      onPressed: () => Navigator.pop(ctx),
                      child: const Text('收起'),
                    ),
                  ],
                ),
              ),
              Flexible(
                child: ListView.separated(
                  shrinkWrap: true,
                  padding: const EdgeInsets.fromLTRB(22, 0, 22, 20),
                  itemCount: selected.length,
                  separatorBuilder: (_, _) => const Divider(height: 24),
                  itemBuilder: (context, index) {
                    final theme = Theme.of(context);
                    final item = selected[index];
                    final photo = item['kind'] == 'photo';
                    return Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          photo ? '照片与图注' : '讲述摘录',
                          style: TextStyle(
                            color: theme.colorScheme.primary,
                            fontWeight: FontWeight.w600,
                          ),
                        ),
                        const SizedBox(height: 6),
                        if (photo)
                          Image.network(
                            widget.api.url('$path/photos/${item['id']}'),
                            height: 170,
                            headers: widget.api.headers,
                            errorBuilder: (_, error, trace) =>
                                const Text('照片暂时无法显示'),
                          ),
                        SelectableText(
                          item['excerpt'] == '' ? '未填写图注' : item['excerpt'],
                          style: theme.textTheme.bodyLarge,
                        ),
                      ],
                    );
                  },
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Future<void> _layout() async {
    final result = await widget.api.request(
      '$path/suggest/memoir-revision',
      method: 'POST',
      data: {'instruction': '只排版'},
    );
    if (!mounted) return;
    const covers = {'水岸': 'water', '远山': 'mountains', '织锦': 'weave'};
    var selected = result['cover'] as String;
    final choice = await showModalBottomSheet<String>(
      context: context,
      showDragHandle: true,
      useSafeArea: true,
      isScrollControlled: true,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, update) {
          final theme = Theme.of(ctx);
          return SafeArea(
            child: SingleChildScrollView(
              padding: const EdgeInsets.fromLTRB(18, 0, 18, 18),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text('选一张封面', style: theme.textTheme.titleLarge),
                  const SizedBox(height: 8),
                  Text(
                    '阿禾推荐「${result['cover']}」。原文会全部保留。${result['placement'] ?? ''}',
                  ),
                  const SizedBox(height: 18),
                  Row(
                    children: [
                      for (final cover in covers.entries)
                        Expanded(
                          child: Semantics(
                            selected: selected == cover.key,
                            button: true,
                            child: InkWell(
                              onTap: () => update(() => selected = cover.key),
                              child: Container(
                                margin: const EdgeInsets.symmetric(
                                  horizontal: 3,
                                ),
                                padding: const EdgeInsets.all(5),
                                decoration: BoxDecoration(
                                  borderRadius: BorderRadius.circular(12),
                                  border: Border.all(
                                    color: selected == cover.key
                                        ? theme.colorScheme.primary
                                        : theme.colorScheme.outlineVariant,
                                    width: 2,
                                  ),
                                ),
                                child: Column(
                                  children: [
                                    AspectRatio(
                                      aspectRatio: 1.5,
                                      child: Image.asset(
                                        'assets/covers/${cover.value}.png',
                                      ),
                                    ),
                                    const SizedBox(height: 6),
                                    Text(cover.key),
                                    Icon(
                                      selected == cover.key
                                          ? Icons.check_circle
                                          : Icons.radio_button_unchecked,
                                      size: 20,
                                      color: selected == cover.key
                                          ? theme.colorScheme.primary
                                          : theme.colorScheme.outline,
                                    ),
                                  ],
                                ),
                              ),
                            ),
                          ),
                        ),
                    ],
                  ),
                  const SizedBox(height: 16),
                  Row(
                    mainAxisAlignment: MainAxisAlignment.spaceBetween,
                    children: [
                      TextButton(
                        onPressed: () => Navigator.pop(ctx),
                        child: const Text('取消'),
                      ),
                      FilledButton(
                        onPressed: () => Navigator.pop(ctx, selected),
                        child: const Text('采用并保存'),
                      ),
                    ],
                  ),
                ],
              ),
            ),
          );
        },
      ),
    );
    if (choice == null || !mounted) return;
    final updated = await widget.api.request(
      path,
      method: 'PATCH',
      data: {'draft': result['text'], 'cover': choice},
    );
    if (!mounted) return;
    setState(() => book = updated);
    tell(context, '已换上「$choice」封面，可以保存到手机了。');
  }

  Future<void> _suggest({bool picked = false, bool notes = false}) async {
    var mode = notes
        ? 'notes'
        : picked
        ? 'draft'
        : 'memoir';
    var instruction = '';
    if (!notes && book['draft'] != '' && widget.aiEnabled()) {
      final choice = await _chooseDraft(picked);
      if (choice == null || !mounted) return;
      (mode, instruction) = choice;
      if (mode == 'layout') {
        await _run(_layout);
        return;
      }
      if (!picked) mode = mode == 'revision' ? 'memoir-revision' : 'memoir';
    }
    await _run(() async {
      final result = await widget.api.request(
        '$path/suggest/$mode',
        method: 'POST',
        data: instruction.isEmpty ? null : {'instruction': instruction},
      );
      if (!mounted) return;
      _write(
        notes: notes,
        picked: notes || picked,
        suggestion: result['text'],
        hint:
            result['notice'] ??
            (mode.endsWith('revision')
                ? '请对照当前稿，看看改过的说法还在不在。采用后会替换现稿。'
                : '请核对人名、年份和细节。可以继续改，采用后才保存。'),
      );
    });
  }

  Future<bool> _memories() async {
    var changed = false;
    await Navigator.push(
      context,
      MaterialPageRoute(
        builder: (_) => Memories(
          api: widget.api,
          path: path,
          items: memories,
          refreshed: (data) => setState(() {
            changed = true;
            reviewDraft = book['draft'] != '';
            memories = readMemories(data);
            entries = (data['entries'] as List).cast<Json>();
          }),
        ),
      ),
    );
    return changed;
  }

  void _write({
    bool notes = false,
    bool picked = false,
    String? suggestion,
    String? hint,
  }) {
    final part = notes ? 'notes' : 'draft';
    Navigator.push(
      context,
      MaterialPageRoute(
        builder: (_) => Editor(
          title: notes ? '笔记' : '书稿',
          original: book[part],
          suggestion: suggestion,
          sourcesLabel: picked || notes ? '核对素材' : '核对往事',
          viewSources: picked || notes
              ? (_materials.isNotEmpty ? _sources : null)
              : _memories,
          action: suggestion == null ? '保存' : '采用并保存',
          hint:
              hint ?? (notes ? '写下下次想聊的事，阿禾会参考这些笔记。' : '可以在这里修改正文，保存后就能放进书里。'),
          save: (value) async {
            final updated = await widget.api.request(
              path,
              method: 'PATCH',
              data: {part: value},
            );
            if (!mounted) return;
            setState(() {
              book = updated;
              if (!notes) reviewDraft = false;
            });
          },
        ),
      ),
    );
  }

  Future<void> _export(String format) => _run(() async {
    final bytes = await widget.api.export(book['id'], format);
    if (!mounted) return;
    final title = (book['title'] as String).replaceAll(
      RegExp(r'[/\\:*?"<>|]'),
      '_',
    );
    try {
      final saved = await FilePicker.saveFile(
        fileName: '$title.$format',
        type: FileType.custom,
        allowedExtensions: [format],
        bytes: bytes,
      );
      if (saved != null && mounted) tell(context, '已保存《${book['title']}》。');
    } catch (_) {
      if (mounted) tell(context, '文件没有保存，请换一个位置再试。');
    }
  });

  Future<void> _tools() async {
    final excerpts = _materials
        .where((e) => e['kind'] != 'photo')
        .map((e) => e['excerpt'] as String)
        .where((text) => text.trim().isNotEmpty);
    final choice = await pickAction(context, [
      (Icons.edit_outlined, '修改书名'),
      (Icons.note_alt_outlined, '我的笔记'),
      if (_materials.isNotEmpty) ...[
        (Icons.bookmark_border_rounded, '已选素材'),
        if (widget.aiEnabled()) ...[
          (Icons.auto_stories_outlined, '用已选素材写稿'),
          (Icons.notes_rounded, '用已选素材整理笔记'),
        ],
      ],
      if (excerpts.isNotEmpty) (Icons.format_quote_rounded, '用原话成稿'),
    ]);
    if (!mounted) return;
    switch (choice) {
      case '修改书名':
        _rename();
      case '我的笔记':
        _write(notes: true);
      case '已选素材':
        _sources();
      case '用已选素材写稿':
        _suggest(picked: true);
      case '用已选素材整理笔记':
        _suggest(notes: true);
      case '用原话成稿':
        _write(
          picked: true,
          suggestion: excerpts.join('\n\n'),
          hint: '在手机上按顺序排好摘录，没发给 AI。可以先修改，采用后才保存。',
        );
    }
  }

  Future<void> _saveFile() async {
    final choice = await pickAction(context, const [
      (Icons.auto_stories_outlined, '电子书 · EPUB'),
      (Icons.print_outlined, '打印装订 · A5 双面 PDF'),
    ]);
    if (choice == null || !mounted) return;
    await _export(choice.endsWith('PDF') ? 'pdf' : 'epub');
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final body = book['draft'] as String;
    return Scaffold(
      appBar: AppBar(
        title: Text(book['title'], overflow: TextOverflow.ellipsis),
        actions: [
          IconButton(
            tooltip: '书稿选项',
            onPressed: busy ? null : _tools,
            icon: const Icon(Icons.more_horiz_rounded),
          ),
        ],
      ),
      body: SafeArea(
        child: Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 680),
            child: ListView(
              padding: const EdgeInsets.fromLTRB(24, 6, 24, 36),
              children: [
                ListTile(
                  contentPadding: EdgeInsets.zero,
                  leading: const Icon(Icons.history_rounded),
                  title: const Text('记下的往事'),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: busy ? null : _memories,
                ),
                const Divider(height: 1),
                if (body.isEmpty) ...[
                  const SizedBox(height: 44),
                  const Center(child: BookCover(width: 104)),
                  const SizedBox(height: 24),
                  Text(
                    '聊过的往事，慢慢就成了一本书。',
                    style: theme.textTheme.bodyLarge,
                    textAlign: TextAlign.center,
                  ),
                  const SizedBox(height: 8),
                  const Text('先看看写得对不对，您点头了才保存。', textAlign: TextAlign.center),
                  const SizedBox(height: 36),
                ] else ...[
                  const SizedBox(height: 18),
                  Wrap(
                    alignment: WrapAlignment.spaceBetween,
                    crossAxisAlignment: WrapCrossAlignment.center,
                    children: [
                      Text('我的书稿', style: theme.textTheme.titleLarge),
                      TextButton.icon(
                        onPressed: busy ? null : () => _write(),
                        icon: const Icon(Icons.edit_outlined, size: 20),
                        label: const Text('编辑'),
                      ),
                    ],
                  ),
                  const SizedBox(height: 8),
                  if (reviewDraft)
                    const Padding(
                      padding: EdgeInsets.only(bottom: 12),
                      child: Text('往事已更新，已保存的书稿不会自动改，请先核对正文。'),
                    ),
                  SelectableText(body, style: theme.textTheme.bodyLarge),
                  const SizedBox(height: 36),
                  FilledButton.icon(
                    onPressed: busy ? null : _saveFile,
                    icon: const Icon(Icons.file_download_outlined),
                    label: const Text('保存到手机'),
                  ),
                  const SizedBox(height: 12),
                ],
                if (body.isEmpty)
                  FilledButton(
                    onPressed: busy ? null : () => _suggest(),
                    child: Text(busy ? '正在整理…' : '整理成书'),
                  )
                else
                  OutlinedButton(
                    onPressed: busy ? null : () => _suggest(),
                    child: Text(busy ? '正在处理…' : '更新书稿'),
                  ),
                if (body.isEmpty)
                  TextButton(
                    onPressed: busy ? null : () => _write(),
                    child: const Text('自己写'),
                  ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class Memories extends StatefulWidget {
  const Memories({
    super.key,
    required this.api,
    required this.path,
    required this.items,
    required this.refreshed,
  });
  final MemoirApi api;
  final String path;
  final List<Json> items;
  final ValueChanged<Json> refreshed;

  @override
  State<Memories> createState() => _MemoriesState();
}

class _MemoriesState extends State<Memories> {
  late List<Json> memories = widget.items;

  Future<void> _change(Json item, String action, [String? text]) async {
    await widget.api.request(
      '${widget.path}/memories/${item['id']}',
      method: 'PUT',
      data: {'action': action, 'text': ?text},
    );
    final data = await widget.api.request(widget.path);
    if (!mounted) return;
    widget.refreshed(data);
    setState(() => memories = readMemories(data));
  }

  Future<void> _options(Json item) async {
    final choice = await pickAction(context, [
      (Icons.edit_outlined, '改一改'),
      if (item['state'] == 'pending') (Icons.check_rounded, '确实是这样'),
      (Icons.bookmark_remove_outlined, '这件事不写进书'),
    ]);
    if (!mounted || choice == null) return;
    if (choice == '改一改') {
      Navigator.push(
        context,
        MaterialPageRoute(
          builder: (_) => Editor(
            title: '改一改',
            hint: '按您记得的来写。聊天里的原话还会留着。',
            original: item['text'],
            allowEmpty: false,
            save: (text) => _change(item, 'correct', text),
          ),
        ),
      );
      return;
    }
    try {
      await _change(item, choice == '确实是这样' ? 'confirm' : 'exclude');
    } catch (e) {
      if (mounted) tell(context, messageFor(e));
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Scaffold(
      appBar: AppBar(title: const Text('记下的往事')),
      body: SafeArea(
        child: Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 680),
            child: memories.isEmpty
                ? const Padding(
                    padding: EdgeInsets.all(28),
                    child: Text('还没记下往事。等您和阿禾聊起从前，故事就会慢慢多起来。'),
                  )
                : ListView.separated(
                    padding: const EdgeInsets.fromLTRB(20, 8, 20, 28),
                    itemCount: memories.length,
                    separatorBuilder: (_, _) => const Divider(height: 1),
                    itemBuilder: (context, index) {
                      final item = memories[index];
                      final originals = item['originals'] as List<Json>?;
                      if (originals != null) {
                        return ExpansionTile(
                          key: ValueKey(item['id']),
                          shape: const Border(),
                          tilePadding: const EdgeInsets.symmetric(vertical: 10),
                          title: Text(
                            item['text'],
                            style: theme.textTheme.bodyLarge,
                          ),
                          subtitle: Padding(
                            padding: const EdgeInsets.only(top: 6),
                            child: Text(
                              originals.length == 1
                                  ? '查看原话'
                                  : '查看 ${originals.length} 条原话',
                              style: TextStyle(
                                color: theme.colorScheme.primary,
                              ),
                            ),
                          ),
                          expandedCrossAxisAlignment:
                              CrossAxisAlignment.stretch,
                          children: [
                            for (final source in originals)
                              ListTile(
                                tileColor:
                                    theme.colorScheme.surfaceContainerLowest,
                                contentPadding: const EdgeInsets.fromLTRB(
                                  16,
                                  10,
                                  8,
                                  10,
                                ),
                                title: Text(
                                  source['text'],
                                  style: theme.textTheme.bodyLarge,
                                ),
                                trailing: const Icon(
                                  Icons.chevron_right_rounded,
                                ),
                                onTap: () => _options(source),
                              ),
                          ],
                        );
                      }
                      return ListTile(
                        contentPadding: const EdgeInsets.symmetric(
                          vertical: 10,
                        ),
                        title: Text(
                          item['text'],
                          style: theme.textTheme.bodyLarge,
                        ),
                        subtitle: item['state'] == 'pending'
                            ? const Text('等您想起来再说，暂不写进书里。')
                            : null,
                        trailing: const Icon(Icons.chevron_right_rounded),
                        onTap: () => _options(item),
                      );
                    },
                  ),
          ),
        ),
      ),
    );
  }
}
