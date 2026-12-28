// A5 双面内页。彩色扉页背面留空，目录或正文从右页开始。
#let book = json("book.json")
#let ink = rgb(book.Style.Ink)
#let accent = rgb(book.Style.Accent)
#set document(title: book.Title)
#set page(paper: "a5", binding: left, margin: 0mm)
#set text(font: "Noto Serif CJK SC", lang: "zh", region: "CN", size: 11pt, fill: rgb("#252826"))
#image("cover.svg", width: 100%, alt: book.Title)
#pagebreak(to: "odd")
#set page(
  margin: (inside: 22mm, outside: 16mm, top: 20mm, bottom: 21mm),
  header: context {
    if here().page() > 3 and book.Title.clusters().len() <= 18 {
      align(center, text(size: 8pt, fill: ink.lighten(34%), tracking: 0.14em, book.Title))
    }
  },
  footer: context align(center, text(size: 9pt, fill: ink, counter(page).display("1"))),
)
#counter(page).update(1)
#show heading.where(level: 1): it => it.body
#let divider = image("mark.svg", width: 23mm, alt: "")
#let body-text(body, short) = {
  set text(size: if short { 13pt } else { 11pt })
  set par(justify: true, leading: 0.75em, spacing: if short { 1.15em } else { 0.78em }, first-line-indent: (amount: 2em, all: true))
  text(body)
  parbreak()
}
#if book.Contents {
  v(5mm)
  text(size: 21pt, fill: ink, weight: "bold", tracking: 0.35em, "目录")
  v(3mm)
  divider
  v(9mm)
  // 页码和链接由实际落版后的标题位置生成。
  context for (i, node) in query(heading.where(level: 1)).enumerate() {
    let section = book.Sections.at(i)
    let dest = node.location()
    let name = if section.Title == "" { book.Title } else { section.Title }
    block(width: 100%, breakable: false, below: 6mm)[
      #link(dest, grid(
        columns: (1fr, auto), gutter: 4mm,
        align: (left + horizon, right + horizon),
        [
          #if section.Label != "" {
            text(size: 10pt, fill: accent, section.Label)
            h(4mm)
          }
          #text(size: 12pt, fill: ink, name)
        ],
        text(size: 11pt, fill: ink, str(counter(page).at(dest).first())),
      ))
    ]
  }
}
#if book.Epigraph != "" {
  v(1fr)
  block(width: 100%, breakable: false, inset: (left: 6mm, right: 6mm, bottom: 12mm))[
    #align(center, divider)
    #v(5mm)
    #set par(leading: 0.95em)
    #align(center, text(size: 13pt, fill: ink, book.Epigraph))
  ]
  if not book.Contents { v(1fr) }
}

#for section in book.Sections {
  pagebreak(weak: true)
  let album = section.ID == "album"
  let short = book.Short and section.Title == ""
  let title = if section.Title == "" { book.Title } else { section.Title }
  v(if short { 26mm } else { 2mm })
  heading(level: 1)[
    #if section.Label != "" {
      text(size: 11pt, fill: accent, tracking: 0.18em, section.Label)
      v(2mm)
    }
    #text(size: if short { 18pt } else { 20pt }, weight: "bold", fill: ink, title)
  ]
  v(1mm)
  divider
  v(if short { 12mm } else { 4mm })
  for (i, item) in section.Blocks.enumerate() {
    if item.Image == "" {
      body-text(item.Text, short)
    } else {
      if album and i > 0 { pagebreak() }
      context {
        let limit = if album { 105mm } else { 64mm }
        let caption = if item.Text != "" { text(size: 9.5pt, fill: ink, item.Text) } else { [] }
        if not album {
          // 在插图仍清楚的前提下，让图注和章末几段留在同一页。
          let space = 189mm - here().position().y - measure(caption, width: 110mm).height - 11mm
          let rest = section.Blocks.slice(i + 1)
          if rest.len() <= 3 and rest.all(b => b.Image == "") {
            let prose = { for b in rest { body-text(b.Text, short) } }
            let left = space - measure(prose, width: 110mm).height
            if left >= 37mm { space = left }
          }
          if space >= 37mm { limit = calc.min(limit, space) }
        }
        block(width: 100%, breakable: item.Text.clusters().len() > 160, above: 4mm, below: 4mm)[
          #align(center)[
            #let photo = image(item.Image, width: 110mm, alt: item.Text)
            #if measure(photo).height > limit {
              image(item.Image, height: limit, alt: item.Text)
            } else { photo }
            #if item.Text != "" {
              v(1mm)
              caption
            }
          ]
        ]
      }
    }
  }
}
