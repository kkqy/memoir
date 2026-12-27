import 'package:flutter/material.dart';

import 'api.dart';
import 'style.dart';

Future<String?> editTitle(BuildContext context, {String? current}) {
  var title = current ?? '';
  return showDialog<String>(
    context: context,
    builder: (ctx) {
      return AlertDialog(
        scrollable: true,
        insetPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
        actionsPadding: const EdgeInsets.fromLTRB(8, 0, 8, 8),
        title: Text(current == null ? '给新书起个名字' : '修改书名'),
        content: TextFormField(
          initialValue: title,
          autofocus: true,
          maxLength: 100,
          decoration: InputDecoration(
            hintText: '我的回忆录',
            helperText: current == null ? '可以先留空，以后再改。' : null,
          ),
          onChanged: (value) => title = value,
          onFieldSubmitted: (value) => Navigator.pop(ctx, value),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: const Text('取消'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, title),
            child: Text(current == null ? '开始记录' : '保存'),
          ),
        ],
      );
    },
  );
}

class Editor extends StatefulWidget {
  const Editor({
    super.key,
    required this.title,
    required this.hint,
    required this.original,
    required this.save,
    this.suggestion,
    this.editLabel = '建议稿',
    this.originalLabel = '当前稿',
    this.viewSources,
    this.sourcesLabel = '核对素材',
    this.action = '保存',
    this.allowEmpty = true,
  });

  final String title, hint, original, action;
  final String editLabel, originalLabel, sourcesLabel;
  final String? suggestion;
  final Future<bool?> Function()? viewSources;
  final bool allowEmpty;
  final Future<void> Function(String) save;

  @override
  State<Editor> createState() => _EditorState();
}

class _EditorState extends State<Editor> {
  late final input = TextEditingController(
    text: widget.suggestion ?? widget.original,
  );
  bool showOriginal = false;
  bool sourcesChanged = false;
  bool busy = false;

  @override
  void dispose() {
    input.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    if (!widget.allowEmpty && input.text.trim().isEmpty) {
      tell(context, '请填写要保留的文字。');
      return;
    }
    setState(() => busy = true);
    try {
      await widget.save(input.text.trim());
      if (mounted) Navigator.pop(context, true);
    } catch (e) {
      if (mounted) {
        setState(() => busy = false);
        tell(context, messageFor(e));
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final compare = widget.suggestion != null && widget.original.isNotEmpty;
    final typing = MediaQuery.viewInsetsOf(context).bottom > 0;
    final style = Theme.of(context).textTheme.bodyLarge;
    return Scaffold(
      appBar: AppBar(
        titleSpacing: 0,
        leadingWidth: 48,
        title: Text(widget.title, style: const TextStyle(fontSize: 19)),
        leading: IconButton(
          icon: const Icon(Icons.close),
          tooltip: '取消',
          onPressed: busy ? null : () => Navigator.pop(context),
        ),
        actions: [
          TextButton(
            onPressed: busy || showOriginal ? null : _save,
            style: TextButton.styleFrom(
              padding: const EdgeInsets.symmetric(horizontal: 8),
            ),
            child: Text(
              busy ? '保存中…' : widget.action,
              style: const TextStyle(fontSize: 16),
            ),
          ),
          const SizedBox(width: 6),
        ],
      ),
      body: SafeArea(
        child: Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 660),
            child: Padding(
              padding: EdgeInsets.fromLTRB(12, 4, 12, typing ? 6 : 16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  if (compare || widget.viewSources != null)
                    Row(
                      children: [
                        if (compare)
                          Expanded(
                            child: SegmentedButton<bool>(
                              showSelectedIcon: false,
                              style: SegmentedButton.styleFrom(
                                padding: EdgeInsets.zero,
                              ),
                              segments: [
                                ButtonSegment(
                                  value: false,
                                  label: Text(widget.editLabel),
                                ),
                                ButtonSegment(
                                  value: true,
                                  label: Text(widget.originalLabel),
                                ),
                              ],
                              selected: {showOriginal},
                              onSelectionChanged: (choice) =>
                                  setState(() => showOriginal = choice.first),
                            ),
                          ),
                        if (widget.viewSources != null)
                          TextButton(
                            style: TextButton.styleFrom(
                              padding: const EdgeInsets.symmetric(
                                horizontal: 4,
                              ),
                            ),
                            onPressed: () async {
                              FocusScope.of(context).unfocus();
                              final changed = await widget.viewSources!();
                              if (mounted && changed == true) {
                                setState(() => sourcesChanged = true);
                              }
                            },
                            child: Text(widget.sourcesLabel),
                          ),
                      ],
                    ),
                  if (!typing)
                    Padding(
                      padding: const EdgeInsets.fromLTRB(4, 8, 4, 12),
                      child: Text(
                        sourcesChanged
                            ? '往事已更新，正文不会自动改，请核对后再保存。'
                            : showOriginal
                            ? '这是${widget.originalLabel}。点“${widget.editLabel}”继续修改。'
                            : widget.hint,
                      ),
                    ),
                  Expanded(
                    child: IndexedStack(
                      index: showOriginal ? 1 : 0,
                      sizing: StackFit.expand,
                      children: [
                        TextField(
                          controller: input,
                          autofocus: widget.suggestion == null,
                          readOnly: busy,
                          expands: true,
                          maxLines: null,
                          keyboardType: TextInputType.multiline,
                          textAlignVertical: TextAlignVertical.top,
                          style: style,
                        ),
                        if (compare)
                          SingleChildScrollView(
                            padding: const EdgeInsets.symmetric(
                              horizontal: 16,
                              vertical: 15,
                            ),
                            child: SelectableText(
                              widget.original,
                              style: style,
                            ),
                          ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}
