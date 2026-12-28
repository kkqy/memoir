import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_localizations/flutter_localizations.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import 'api.dart';
import 'book.dart';
import 'style.dart';

const _storage = FlutterSecureStorage();
const _invitations = MethodChannel('memoir/invitation');

void main() async {
  WidgetsFlutterBinding.ensureInitialized();
  MemoirApi? api;
  final saved = await _storage.read(key: 'memoir');
  if (saved != null) {
    final data = jsonDecode(saved) as Json;
    api = MemoirApi(data['address'], data['code']);
  }
  final invitation = api == null
      ? await _invitations.invokeMethod<String>('initial')
      : null;
  runApp(MemoirApp(initialApi: api, initialInvitation: invitation));
}

class MemoirApp extends StatefulWidget {
  const MemoirApp({super.key, this.initialApi, this.initialInvitation});
  final MemoirApi? initialApi;
  final String? initialInvitation;

  @override
  State<MemoirApp> createState() => _MemoirAppState();
}

class _MemoirAppState extends State<MemoirApp> {
  late MemoirApi? api = widget.initialApi;
  late String? invitation = widget.initialInvitation;
  Key? loginKey;

  @override
  void initState() {
    super.initState();
    _invitations.setMethodCallHandler((call) async {
      if (call.method == 'open' && api == null) {
        setState(() {
          invitation = call.arguments as String;
          loginKey = UniqueKey();
        });
      }
    });
  }

  Future<void> _changeAccount(MemoirApi? value) async {
    if (value == null) {
      await _storage.delete(key: 'memoir');
      PaintingBinding.instance.imageCache.clear();
    } else {
      await _storage.write(
        key: 'memoir',
        value: jsonEncode({'address': value.base, 'code': value.code}),
      );
    }
    api?.close();
    if (!mounted) return;
    setState(() {
      api = value;
      invitation = null;
    });
  }

  @override
  void dispose() {
    _invitations.setMethodCallHandler(null);
    api?.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: '拾光',
      debugShowCheckedModeBanner: false,
      theme: memoirTheme(Brightness.light),
      darkTheme: memoirTheme(Brightness.dark),
      locale: const Locale('zh', 'CN'),
      localizationsDelegates: GlobalMaterialLocalizations.delegates,
      supportedLocales: const [Locale('zh', 'CN')],
      home: api == null
          ? SignIn(
              key: loginKey,
              onSignIn: _changeAccount,
              invitation: invitation,
            )
          : _ChatSession(api: api!, onExit: () => _changeAccount(null)),
    );
  }
}

({String address, String code}) readInvitation(String input) {
  final link = Uri.tryParse(input.trim());
  if (link != null &&
      (link.scheme == 'https' || link.scheme == 'http') &&
      link.host.isNotEmpty) {
    final code = Uri.splitQueryString(link.fragment)['invite'];
    if (code != null && code.isNotEmpty) {
      return (address: link.origin, code: code);
    }
  }
  throw const RequestError('请粘贴完整的邀请链接。');
}

class SignIn extends StatefulWidget {
  const SignIn({super.key, required this.onSignIn, this.invitation});
  final Future<void> Function(MemoirApi) onSignIn;
  final String? invitation;

  @override
  State<SignIn> createState() => _SignInState();
}

class _SignInState extends State<SignIn> {
  final address = TextEditingController(
    text: const String.fromEnvironment('MEMOIR_SERVER'),
  );
  final code = TextEditingController();
  late final invitation = TextEditingController(text: widget.invitation);
  late bool invited = widget.invitation != null;
  bool manual = false;
  bool busy = false;
  String? error;

  @override
  void dispose() {
    address.dispose();
    code.dispose();
    invitation.dispose();
    super.dispose();
  }

  Future<void> _enter() async {
    if (busy) return;
    setState(() {
      busy = true;
      error = null;
    });
    MemoirApi? candidate;
    try {
      final account = manual
          ? (address: address.text, code: code.text.trim())
          : readInvitation(invitation.text);
      candidate = MemoirApi(account.address, account.code);
      await candidate.request('');
      await widget.onSignIn(candidate);
    } catch (e) {
      candidate?.close();
      if (mounted) setState(() => error = messageFor(e));
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Scaffold(
      body: SafeArea(
        child: Center(
          child: SingleChildScrollView(
            padding: const EdgeInsets.symmetric(horizontal: 26, vertical: 32),
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 430),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  const Center(child: AheAvatar(size: 108)),
                  const SizedBox(height: 20),
                  Text(
                    '拾光',
                    textAlign: TextAlign.center,
                    style: theme.textTheme.headlineMedium!.copyWith(
                      color: theme.colorScheme.primary,
                      letterSpacing: 4,
                      fontSize: 34,
                    ),
                  ),
                  const SizedBox(height: 8),
                  Text(
                    '和阿禾聊家常，慢慢写成一本书',
                    textAlign: TextAlign.center,
                    style: theme.textTheme.bodyLarge,
                  ),
                  const SizedBox(height: 40),
                  if (invited)
                    Text(
                      '已收到邀请',
                      style: theme.textTheme.titleMedium?.copyWith(
                        color: theme.colorScheme.primary,
                      ),
                      textAlign: TextAlign.center,
                    )
                  else if (manual) ...[
                    TextField(
                      controller: address,
                      keyboardType: TextInputType.url,
                      autocorrect: false,
                      textInputAction: TextInputAction.next,
                      decoration: const InputDecoration(labelText: '服务地址'),
                    ),
                    const SizedBox(height: 18),
                    TextField(
                      controller: code,
                      obscureText: true,
                      autocorrect: false,
                      enableSuggestions: false,
                      onSubmitted: (_) => _enter(),
                      decoration: const InputDecoration(labelText: '试访码'),
                    ),
                  ] else
                    TextField(
                      controller: invitation,
                      obscureText: true,
                      autocorrect: false,
                      enableSuggestions: false,
                      onSubmitted: (_) => _enter(),
                      decoration: const InputDecoration(
                        labelText: '粘贴邀请链接',
                        prefixIcon: Icon(Icons.link_rounded),
                      ),
                    ),
                  if (error != null)
                    Padding(
                      padding: const EdgeInsets.only(top: 10),
                      child: Text(
                        error!,
                        style: TextStyle(color: theme.colorScheme.error),
                      ),
                    ),
                  const SizedBox(height: 18),
                  FilledButton(
                    onPressed: busy ? null : _enter,
                    child: Text(busy ? '正在打开…' : '开始聊天'),
                  ),
                  const SizedBox(height: 8),
                  TextButton(
                    onPressed: busy
                        ? null
                        : () => setState(() {
                            error = null;
                            if (invited) {
                              invited = false;
                              invitation.clear();
                            } else {
                              manual = !manual;
                            }
                          }),
                    child: Text(
                      invited
                          ? '换一个邀请'
                          : manual
                          ? '改用邀请链接'
                          : '用试访码登录',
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

class _ChatSession extends StatefulWidget {
  const _ChatSession({required this.api, required this.onExit});
  final MemoirApi api;
  final VoidCallback onExit;
  @override
  State<_ChatSession> createState() => _ChatSessionState();
}

class _ChatSessionState extends State<_ChatSession>
    with WidgetsBindingObserver {
  Json? data;
  String? error;
  bool watching = false;
  Timer? retry;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _load();
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    retry?.cancel();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      _watchServices();
    } else {
      retry?.cancel();
    }
  }

  bool get _canWatch =>
      mounted &&
      data?['watch_services'] == true &&
      (WidgetsBinding.instance.lifecycleState ?? AppLifecycleState.resumed) ==
          AppLifecycleState.resumed;

  Future<void> _watchServices() async {
    if (watching || !_canWatch) return;
    watching = true;
    try {
      while (_canWatch) {
        final ai = data!['ai'];
        final speech = data!['speech'];
        final services = await widget.api.request(
          '/services?ai=$ai&speech=$speech',
        );
        if (!mounted) return;
        if (ai != services['ai'] ||
            speech != services['speech'] ||
            data!['call'] != services['call']) {
          setState(() => data!.addAll(services));
        }
      }
    } catch (_) {
      // 等服务恢复时沿用上次的状态，别打断正在输入的话。
      if (_canWatch) retry = Timer(const Duration(seconds: 5), _watchServices);
    } finally {
      watching = false;
    }
  }

  Future<void> _load() async {
    try {
      final response = await widget.api.request('');
      if (!mounted) return;
      setState(() {
        data = response;
        error = null;
      });
      _watchServices();
    } catch (e) {
      if (mounted) setState(() => error = messageFor(e));
    }
  }

  @override
  Widget build(BuildContext context) {
    if (data != null) {
      return BookPage(
        api: widget.api,
        id: data!['book']['id'],
        ai: data!['ai'],
        speech: data!['speech'],
        call: data!['call'],
        onExit: widget.onExit,
      );
    }
    return Scaffold(
      body: SafeArea(
        child: Center(
          child: error == null
              ? const CircularProgressIndicator()
              : Padding(
                  padding: const EdgeInsets.all(24),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(error!),
                      const SizedBox(height: 16),
                      FilledButton(onPressed: _load, child: const Text('再试一次')),
                      TextButton(
                        onPressed: widget.onExit,
                        child: const Text('换个账号'),
                      ),
                    ],
                  ),
                ),
        ),
      ),
    );
  }
}
