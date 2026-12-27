import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:image_picker/image_picker.dart';

import 'api.dart';
import 'editor.dart';
import 'manuscript.dart';
import 'style.dart';
import 'voice.dart';

class BookPage extends StatefulWidget {
  const BookPage({
    super.key,
    required this.api,
    required this.id,
    required this.ai,
    required this.speech,
    required this.call,
    this.onExit,
    this.onSwitch,
  });
  final MemoirApi api;
  final int id;
  final bool ai, speech, call;
  final VoidCallback? onExit, onSwitch;
  @override
  State<BookPage> createState() => _BookPageState();
}

class _BookPageState extends State<BookPage> {
  final message = TextEditingController();
  final scroll = ScrollController();
  Uint8List? photo;
  bool dictated = false;
  bool greeted = false;
  Json? pending;
  List<Json> memories = [];
  bool busy = false;
  Json? book;
  List<Json> entries = [];
  String? error;
  String get path => '/${widget.id}';

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    message.dispose();
    scroll.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final data = await widget.api.request(path);
      if (!mounted) return;
      setState(() {
        entries = (data['entries'] as List).cast<Json>();
        if (book == null) greeted = entries.isEmpty;
        book = data['book'] as Json;
        memories = (data['memories'] as List? ?? []).cast<Json>();
        pending = null;
        error = null;
      });
    } catch (e) {
      if (mounted) setState(() => error = messageFor(e));
    }
  }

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

  Future<void> _send() async {
    final body = message.text.trim();
    if (body.isEmpty && photo == null) return;
    final image = photo;
    final voice = dictated;
    FocusScope.of(context).unfocus();
    setState(() {
      pending = {
        'kind': image == null ? 'text' : 'photo',
        'body': body,
        'image': image,
      };
      message.clear();
      photo = null;
      dictated = false;
    });
    if (scroll.hasClients) scroll.jumpTo(0);
    await _run(() async {
      Json result;
      try {
        result = await widget.api.request(
          '$path/entries',
          method: 'POST',
          data: {
            'body': body,
            'voice': voice,
            if (image != null) 'photo': base64Encode(image),
          },
        );
      } catch (_) {
        if (mounted) {
          setState(() {
            pending = null;
            message.text = body;
            dictated = voice;
            photo = image;
          });
        }
        rethrow;
      }
      if (!mounted) return;
      if (result['notice'] != null) tell(context, result['notice']);
      await _load();
      if (scroll.hasClients) scroll.jumpTo(0);
    });
  }

  Future<void> _choosePhoto() async {
    final choice = await pickAction(context, const [
      (Icons.photo_library_outlined, '从相册选择'),
      (Icons.camera_alt_outlined, '拍照'),
    ]);
    if (choice == null || !mounted) return;
    final source = choice == '拍照' ? ImageSource.camera : ImageSource.gallery;
    try {
      final image = await ImagePicker().pickImage(
        source: source,
        maxWidth: 2400,
        maxHeight: 2400,
        imageQuality: 92,
      );
      if (image == null) return;
      final bytes = await image.readAsBytes();
      if (mounted) setState(() => photo = bytes);
    } catch (_) {
      if (mounted) tell(context, '照片没有打开，请重新选择。');
    }
  }

  Future<void> _voice(bool call) async {
    FocusScope.of(context).unfocus();
    final result = await Navigator.push<String>(
      context,
      MaterialPageRoute(
        fullscreenDialog: true,
        builder: (_) => VoicePage(
          api: widget.api,
          id: widget.id,
          call: call,
          title: book!['title'],
        ),
      ),
    );
    if (!mounted) return;
    if (call) {
      await _load();
      if (scroll.hasClients) scroll.jumpTo(0);
    } else if (result != null && result.isNotEmpty) {
      message.text += result;
      message.selection = TextSelection.collapsed(offset: message.text.length);
      dictated = true;
    }
  }

  Future<void> _saveExcerpt(Json item, bool selected, [String? excerpt]) async {
    await widget.api.request(
      '$path/entries/${item['id']}',
      method: 'PATCH',
      data: {'selected': selected, 'excerpt': ?excerpt},
    );
    if (!mounted) return;
    await _load();
  }

  void _correct(Json item) {
    final voice = item['kind'] == 'voice';
    Navigator.push(
      context,
      MaterialPageRoute(
        builder: (_) => Editor(
          title: voice ? '校对转写' : '修改错字',
          hint: '阿禾会记住改过的话。已经选好的摘录和书稿不会跟着改。',
          original: item['original'] ?? item['body'],
          suggestion: item['body'],
          editLabel: '校对稿',
          originalLabel: voice ? '最初转写' : '原来的话',
          allowEmpty: false,
          save: (value) async {
            await widget.api.request(
              '$path/entries/${item['id']}/transcript',
              method: 'PUT',
              data: {'text': value},
            );
            if (mounted) await _load();
          },
        ),
      ),
    );
  }

  void _excerpt(Json item) {
    final isPhoto = item['kind'] == 'photo';
    Navigator.push(
      context,
      MaterialPageRoute(
        builder: (_) => Editor(
          title: isPhoto ? '选入照片' : '摘录原话',
          hint: isPhoto
              ? '这张照片会附在书后。下方是随照片一同印出的图注，可以修改或留空。'
              : '只保留愿意写进书里的部分。可以修正听错的字，原话会留在聊天里。',
          original: item['excerpt'],
          allowEmpty: isPhoto,
          action: '选入',
          save: (value) => _saveExcerpt(item, true, value),
        ),
      ),
    );
  }

  Future<void> _options(Json item) async {
    final photo = item['kind'] == 'photo';
    final selected = item['selected'] == true && item['eligible'] != false;
    final action = await pickAction(context, [
      if (!photo)
        (Icons.edit_outlined, item['kind'] == 'voice' ? '校对转写' : '修改错字'),
      if (photo)
        (Icons.photo_outlined, selected ? '修改图注' : '把照片放进书里')
      else
        (Icons.bookmark_add_outlined, selected ? '修改摘录' : '摘录原话'),
      if (!photo || selected)
        (Icons.bookmark_remove_outlined, photo ? '把照片移出书' : '这段不写进书'),
    ]);
    if (action == null || !mounted) return;
    switch (action) {
      case '修改错字':
      case '校对转写':
        _correct(item);
      case '把照片移出书':
      case '这段不写进书':
        await _run(() async {
          await _saveExcerpt(item, false);
          if (!mounted) return;
          tell(
            context,
            photo
                ? '照片已移出书，聊天里还留着。'
                : book!['draft'] == ''
                ? '整理时会略过这段，聊天里还留着。'
                : '整理时会略过这段，已保存的书稿请另行修改。',
          );
        });
      default:
        _excerpt(item);
    }
  }

  Future<void> _more() async {
    final action = await pickAction(context, [
      if (book != null) (Icons.menu_book_rounded, '我的回忆录'),
      if (widget.onSwitch != null) (Icons.library_books_outlined, '切换回忆录'),
      if (widget.onExit != null) (Icons.logout_rounded, '退出登录'),
    ]);
    if (!mounted) return;
    switch (action) {
      case '我的回忆录':
        await Navigator.push(
          context,
          MaterialPageRoute(
            builder: (_) => Manuscript(
              api: widget.api,
              book: book!,
              entries: entries,
              memories: memories,
              aiEnabled: () => widget.ai,
            ),
          ),
        );
        if (mounted) await _load();
      case '切换回忆录':
        widget.onSwitch!();
      case '退出登录':
        widget.onExit!();
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final colors = theme.colorScheme;
    return Scaffold(
      appBar: AppBar(
        backgroundColor: colors.surfaceContainerLowest,
        toolbarHeight: 74,
        titleSpacing: 18,
        title: Row(
          children: [
            const AheAvatar(size: 46),
            const SizedBox(width: 12),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text('阿禾', style: theme.textTheme.titleLarge),
                  Text(
                    widget.ai ? 'AI 陪伴' : '只记录，不回话',
                    style: theme.textTheme.bodyMedium!.copyWith(
                      fontSize: 14,
                      height: 1.25,
                    ),
                  ),
                ],
              ),
            ),
          ],
        ),
        actions: [
          if (widget.call && book != null)
            IconButton(
              onPressed: busy ? null : () => _voice(true),
              tooltip: '语音通话',
              icon: const Icon(Icons.call_outlined, size: 27),
            ),
          IconButton(
            tooltip: '更多',
            onPressed: busy ? null : _more,
            icon: const Icon(Icons.more_horiz_rounded, size: 30),
          ),
          const SizedBox(width: 8),
        ],
      ),
      body: SafeArea(
        child: Column(
          children: [
            Expanded(
              child: Center(
                child: ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 720),
                  child: error != null
                      ? Column(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Text(error!),
                            TextButton(
                              onPressed: _load,
                              child: const Text('再试一次'),
                            ),
                          ],
                        )
                      : book == null
                      ? const CircularProgressIndicator()
                      : _conversation(theme),
                ),
              ),
            ),
            if (book != null && error == null) _composer(theme),
          ],
        ),
      ),
    );
  }

  Widget _conversation(ThemeData theme) {
    final sending = pending != null;
    final typing = sending && widget.ai;
    final count = entries.length + (sending ? 1 : 0) + (typing ? 1 : 0);
    final hello = {
      'kind': 'question',
      'body': widget.ai ? '您好，我是阿禾。\n今天过得怎么样呀？' : '阿禾暂时还不能回话。\n您可以先写下往事，发几张照片。',
    };
    return Align(
      alignment: Alignment.topCenter,
      child: ListView.builder(
        controller: scroll,
        reverse: true,
        shrinkWrap: true,
        padding: const EdgeInsets.fromLTRB(14, 4, 14, 20),
        itemCount: greeted ? count + 1 : count,
        itemBuilder: (context, index) {
          final i = count - index - 1;
          if (i < 0) return _bubble(theme, hello);
          if (i < entries.length) return _bubble(theme, entries[i]);
          if (i == entries.length) return _bubble(theme, pending!);
          return _bubble(theme, const {
            'kind': 'question',
            'body': '正在输入…',
          }, typing: true);
        },
      ),
    );
  }

  Widget _bubble(ThemeData theme, Json item, {bool typing = false}) {
    final colors = theme.colorScheme;
    final incoming = item['kind'] == 'question';
    final body = item['body'] as String;
    final picture = item['kind'] == 'photo';
    const large = Radius.circular(18);
    const small = Radius.circular(5);
    return Padding(
      padding: EdgeInsets.only(
        top: 18,
        left: incoming ? 0 : 54,
        right: incoming ? 26 : 0,
      ),
      child: Row(
        mainAxisAlignment: incoming
            ? MainAxisAlignment.start
            : MainAxisAlignment.end,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (incoming) ...[const AheAvatar(), const SizedBox(width: 10)],
          Flexible(
            child: Material(
              color: incoming
                  ? colors.surfaceContainerLowest
                  : colors.primaryContainer,
              borderRadius: BorderRadius.only(
                topLeft: incoming ? small : large,
                topRight: incoming ? large : small,
                bottomLeft: large,
                bottomRight: large,
              ),
              clipBehavior: Clip.antiAlias,
              child: InkWell(
                onLongPress: incoming || busy ? null : () => _options(item),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    if (picture)
                      ConstrainedBox(
                        constraints: const BoxConstraints(
                          maxHeight: 240,
                          maxWidth: 240,
                        ),
                        child: item['image'] != null
                            ? Image.memory(
                                item['image'],
                                cacheWidth: 800,
                                semanticLabel: '照片',
                              )
                            : Image.network(
                                widget.api.url('$path/photos/${item['id']}'),
                                headers: widget.api.headers,
                                cacheWidth: 800,
                                semanticLabel: '照片',
                                errorBuilder: (_, error, trace) =>
                                    const Padding(
                                      padding: EdgeInsets.all(14),
                                      child: Text('照片暂时无法显示'),
                                    ),
                              ),
                      ),
                    if (body.isNotEmpty)
                      Padding(
                        padding: const EdgeInsets.symmetric(
                          horizontal: 15,
                          vertical: 11,
                        ),
                        child: Text(
                          body,
                          style: typing
                              ? theme.textTheme.bodyMedium
                              : theme.textTheme.bodyLarge!.copyWith(
                                  fontSize: 19,
                                  height: 1.5,
                                  color: incoming
                                      ? colors.onSurface
                                      : colors.onPrimaryContainer,
                                ),
                        ),
                      ),
                  ],
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _composer(ThemeData theme) {
    final availableHeight =
        MediaQuery.sizeOf(context).height -
        MediaQuery.viewInsetsOf(context).bottom;
    final colors = theme.colorScheme;
    return ColoredBox(
      color: colors.surfaceContainerLowest,
      child: Center(
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 720),
          child: Padding(
            padding: const EdgeInsets.fromLTRB(8, 10, 8, 12),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (photo != null)
                  Row(
                    children: [
                      const SizedBox(width: 10),
                      Image.memory(
                        photo!,
                        height: 64,
                        width: 64,
                        fit: BoxFit.cover,
                        cacheWidth: 180,
                      ),
                      IconButton(
                        icon: const Icon(Icons.close),
                        tooltip: '移除照片',
                        onPressed: () => setState(() => photo = null),
                      ),
                    ],
                  ),
                Row(
                  crossAxisAlignment: CrossAxisAlignment.end,
                  children: [
                    if (widget.speech)
                      IconButton(
                        tooltip: '语音输入',
                        color: colors.primary,
                        onPressed: busy ? null : () => _voice(false),
                        icon: const Icon(Icons.mic_none_rounded, size: 30),
                      ),
                    Expanded(
                      child: TextField(
                        controller: message,
                        readOnly: busy,
                        minLines: 1,
                        maxLines: availableHeight < 380 ? 1 : 3,
                        keyboardType: TextInputType.multiline,
                        style: theme.textTheme.bodyLarge!.copyWith(
                          height: 1.45,
                        ),
                        decoration: InputDecoration(
                          hintText: photo == null ? '说点什么…' : '照片说明',
                          contentPadding: const EdgeInsets.symmetric(
                            horizontal: 16,
                            vertical: 11,
                          ),
                          fillColor: colors.surface,
                          enabledBorder: OutlineInputBorder(
                            borderSide: BorderSide.none,
                            borderRadius: BorderRadius.circular(24),
                          ),
                          focusedBorder: OutlineInputBorder(
                            borderSide: BorderSide(color: colors.primary),
                            borderRadius: BorderRadius.circular(24),
                          ),
                        ),
                      ),
                    ),
                    const SizedBox(width: 4),
                    ValueListenableBuilder(
                      valueListenable: message,
                      builder: (_, value, _) =>
                          photo == null && value.text.trim().isEmpty
                          ? IconButton(
                              tooltip: '添加照片',
                              onPressed: busy ? null : _choosePhoto,
                              icon: const Icon(
                                Icons.add_photo_alternate_outlined,
                                size: 28,
                              ),
                            )
                          : IconButton.filled(
                              tooltip: '发送',
                              onPressed: busy ? null : _send,
                              icon: const Icon(Icons.arrow_upward_rounded),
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
}
