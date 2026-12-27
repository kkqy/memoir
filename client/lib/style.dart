import 'package:flutter/material.dart';

const pine = Color(0xff21634e);
const clay = Color(0xffae603d);

ThemeData memoirTheme(Brightness brightness) {
  final dark = brightness == Brightness.dark;
  final colors = ColorScheme.fromSeed(
    brightness: brightness,
    seedColor: pine,
    primary: dark ? const Color(0xff9cd5c2) : pine,
    secondary: dark ? const Color(0xfff3b594) : clay,
    surface: dark ? const Color(0xff172320) : const Color(0xfff5f5f0),
    surfaceContainerLowest: dark
        ? const Color(0xff21312e)
        : const Color(0xffffffff),
    primaryContainer: dark ? const Color(0xff235740) : const Color(0xffd0efd7),
    onPrimaryContainer: dark
        ? const Color(0xfff2fff4)
        : const Color(0xff183924),
    onSurface: dark ? const Color(0xfff8f6ed) : const Color(0xff20332b),
    onSurfaceVariant: dark ? const Color(0xffc2cec8) : const Color(0xff5d6962),
  );
  final theme = ThemeData(colorScheme: colors, useMaterial3: true);
  final border = OutlineInputBorder(
    borderRadius: BorderRadius.circular(14),
    borderSide: BorderSide(color: colors.outlineVariant),
  );
  return theme.copyWith(
    scaffoldBackgroundColor: colors.surface,
    appBarTheme: AppBarTheme(
      centerTitle: false,
      backgroundColor: colors.surface,
      surfaceTintColor: Colors.transparent,
      foregroundColor: colors.onSurface,
    ),
    listTileTheme: ListTileThemeData(
      minTileHeight: 60,
      iconColor: colors.primary,
      titleTextStyle: theme.textTheme.titleMedium!.copyWith(
        fontSize: 18,
        color: colors.onSurface,
      ),
    ),
    textTheme: theme.textTheme.copyWith(
      headlineMedium: theme.textTheme.headlineMedium!.copyWith(
        fontSize: 29,
        color: colors.onSurface,
        fontWeight: FontWeight.w700,
      ),
      titleLarge: theme.textTheme.titleLarge!.copyWith(
        fontSize: 21,
        height: 1.4,
        color: colors.onSurface,
        fontWeight: FontWeight.w600,
      ),
      bodyLarge: theme.textTheme.bodyLarge!.copyWith(
        fontSize: 18,
        height: 1.65,
        color: colors.onSurface,
      ),
      bodyMedium: theme.textTheme.bodyMedium!.copyWith(
        fontSize: 15,
        height: 1.55,
        color: colors.onSurfaceVariant,
      ),
    ),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: colors.surfaceContainerLowest,
      border: border,
      enabledBorder: border,
      contentPadding: const EdgeInsets.symmetric(horizontal: 16, vertical: 15),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        minimumSize: const Size(48, 52),
        textStyle: theme.textTheme.labelLarge!.copyWith(
          fontSize: 17,
          fontWeight: FontWeight.w600,
        ),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
      ),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        minimumSize: const Size(48, 50),
        textStyle: theme.textTheme.labelLarge!.copyWith(fontSize: 16),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
      ),
    ),
    snackBarTheme: const SnackBarThemeData(behavior: SnackBarBehavior.floating),
  );
}

void tell(BuildContext context, String message) {
  ScaffoldMessenger.of(context)
    ..hideCurrentSnackBar()
    ..showSnackBar(SnackBar(content: Text(message)));
}

// 书封上的落日、山影与水纹随尺寸一起缩放。
class BookCover extends StatelessWidget {
  const BookCover({super.key, this.index = 0, this.width = 88});
  final int index;
  final double width;

  @override
  Widget build(BuildContext context) {
    const covers = [
      pine,
      Color(0xff8c4f3c),
      Color(0xff405a71),
      Color(0xff726041),
    ];
    return Container(
      width: width,
      height: width * 1.34,
      decoration: BoxDecoration(
        color: covers[index % covers.length],
        borderRadius: BorderRadius.circular(4),
        boxShadow: const [
          BoxShadow(
            color: Color(0x30281c11),
            offset: Offset(2, 5),
            blurRadius: 9,
          ),
        ],
      ),
      child: CustomPaint(painter: _Landscape()),
    );
  }
}

class _Landscape extends CustomPainter {
  @override
  void paint(Canvas canvas, Size size) {
    canvas.scale(size.width / 100);
    canvas.clipRect(const Rect.fromLTWH(0, 0, 100, 134));
    final brush = Paint()..color = const Color(0xffebbc81);
    canvas.drawCircle(const Offset(66, 45), 12, brush);
    brush.color = const Color(0x35ffefd1);
    canvas.drawPath(
      Path()
        ..moveTo(0, 66)
        ..quadraticBezierTo(17, 63, 31, 50)
        ..quadraticBezierTo(39, 42, 52, 55)
        ..quadraticBezierTo(63, 66, 81, 59)
        ..lineTo(100, 50)
        ..lineTo(100, 88)
        ..lineTo(0, 88)
        ..close(),
      brush,
    );
    brush.color = const Color(0x62092321);
    canvas.drawPath(
      Path()
        ..moveTo(0, 59)
        ..quadraticBezierTo(25, 56, 48, 69)
        ..quadraticBezierTo(67, 78, 100, 57)
        ..lineTo(100, 87)
        ..lineTo(0, 87)
        ..close(),
      brush,
    );
    brush
      ..style = PaintingStyle.stroke
      ..strokeWidth = 0.85
      ..color = const Color(0xdcefd4aa);
    for (int i = 0; i < 6; i++) {
      final y = 77.0 + i * 4;
      canvas.drawPath(
        Path()
          ..moveTo(6, y)
          ..cubicTo(39, y - 5, 57, y + 6, 104, y - 2),
        brush,
      );
    }
    canvas.drawLine(const Offset(36, 114), const Offset(72, 114), brush);
    brush
      ..style = PaintingStyle.fill
      ..color = const Color(0x3700120e);
    canvas.drawRect(const Rect.fromLTWH(0, 0, 9, 134), brush);
    brush.color = const Color(0x40fffcdb);
    canvas.drawRect(const Rect.fromLTWH(8, 0, 1, 134), brush);
    brush.color = const Color(0xffdf9363);
    canvas.drawPath(
      Path()
        ..moveTo(79, 0)
        ..lineTo(87, 0)
        ..lineTo(87, 23)
        ..lineTo(83, 20)
        ..lineTo(79, 23)
        ..close(),
      brush,
    );
  }

  @override
  bool shouldRepaint(_Landscape oldDelegate) => false;
}

class AheAvatar extends StatelessWidget {
  const AheAvatar({super.key, this.size = 40});
  final double size;

  @override
  Widget build(BuildContext context) => ClipOval(
    child: Image.asset(
      'assets/ahe.png',
      width: size,
      cacheWidth: size > 60 ? 360 : 152,
      height: size,
      fit: BoxFit.cover,
      excludeFromSemantics: true,
    ),
  );
}

Future<String?> pickAction(
  BuildContext context,
  List<(IconData, String)> options,
) {
  FocusScope.of(context).unfocus();
  return showModalBottomSheet<String>(
    context: context,
    showDragHandle: true,
    useSafeArea: true,
    isScrollControlled: true,
    builder: (ctx) => SafeArea(
      child: ListView(
        shrinkWrap: true,
        padding: const EdgeInsets.fromLTRB(10, 0, 10, 16),
        children: [
          for (final (icon, label) in options)
            ListTile(
              leading: Icon(icon),
              title: Text(label),
              onTap: () => Navigator.pop(ctx, label),
            ),
        ],
      ),
    ),
  );
}
