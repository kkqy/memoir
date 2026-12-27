// A5 双面内页。扉页背面留空，正文从右页起排。
#let book = json("book.json")
#set document(title: book.Title)
#set page(paper: "a5", binding: left, margin: (inside: 22mm, outside: 16mm, top: 20mm, bottom: 21mm))
#set text(font: "Noto Serif CJK SC", lang: "zh", region: "CN", size: 11pt)
#let ochre = rgb("#995836")
#let ink = rgb("#243e37")
#align(center)[
  #v(0.27fr)
  #line(length: 18mm, stroke: 0.75pt + ochre)
  #v(7mm)
  #text(size: 22pt, weight: "bold", fill: ink, book.Title)
  #v(7mm)
  #line(length: 18mm, stroke: 0.75pt + ochre)
  #v(0.73fr)
]
#pagebreak(to: "odd")
#set page(
  header: context {
    if counter(page).get().first() > 1 and book.Title.clusters().len() <= 18 {
      align(center, text(size: 8pt, fill: gray, book.Title))
    }
  },
  footer: context align(center, text(size: 9pt, fill: ink, counter(page).display("1"))),
)
#counter(page).update(1)
// 第一篇故事常常只有几句话，给短篇留出更宽松的阅读空间。
#let short = book.Paragraphs.join("").clusters().len() <= 160 and book.Paragraphs.len() <= 5
#if short {
  v(33mm)
  align(center, line(length: 12mm, stroke: 0.6pt + ochre))
  v(10mm)
}
#set text(size: if short { 13pt } else { 11pt })
#set par(justify: true, leading: 0.83em, spacing: if short { 1.3em } else { 0.83em }, first-line-indent: (amount: 2em, all: true))
#for paragraph in book.Paragraphs {
  text(paragraph)
  parbreak()
}
#for (i, photo) in book.Photos.enumerate() {
  pagebreak()
  set par(justify: false, first-line-indent: 0pt)
  align(center)[
    #v(5mm)
    #image(photo.Name, width: 100%, height: 111mm, fit: "contain")
    #v(5mm)
    #text(size: 9pt, fill: ochre)[#(i + 1)]
    #v(2mm)
    #text(size: 10pt, photo.Caption)
  ]
}
