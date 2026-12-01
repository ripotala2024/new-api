"""安装器的可选终端界面。这里只收集输入，不执行 kubectl。"""
from prompt_toolkit import Application, prompt
from prompt_toolkit.data_structures import Point
from prompt_toolkit.key_binding import KeyBindings
from prompt_toolkit.keys import Keys
from prompt_toolkit.layout import DynamicContainer, HSplit, Layout, VSplit, Window
from prompt_toolkit.layout.controls import FormattedTextControl
from prompt_toolkit.layout.dimension import Dimension
from prompt_toolkit.styles import Style
from prompt_toolkit.widgets import Frame

STYLE = Style.from_dict({
    'title': 'bold', 'hint': 'italic', 'selected': 'reverse bold',
    'frame.label': 'bold', 'query': 'bold',
})


def read_value(question, default='', secret=False):
    # 密码不预填到编辑缓冲区；空输入由调用者解释为保留已有值。
    return prompt(question, default='' if secret else default, is_password=secret)


def matching_options(options, term):
    return [index for index, (key, text) in enumerate(options)
            if all(word in f'{key} {text}'.casefold() for word in term.casefold().split())]


def select(title, options, default=0, header=''):
    bindings = KeyBindings()
    term, pos = '', default
    matches = matching_options(options, term)

    def move(step):
        nonlocal pos
        if matches:
            pos = max(0, min(len(matches) - 1, pos + step))

    def update(value):
        nonlocal term, matches, pos
        term = value
        matches = matching_options(options, term)
        pos = 0

    @bindings.add('up')
    def up(event):
        move(-1)

    @bindings.add('down')
    def down(event):
        move(1)

    @bindings.add('pageup')
    def page_up(event):
        move(-8)

    @bindings.add('pagedown')
    def page_down(event):
        move(8)

    @bindings.add('home')
    def first(event):
        move(-len(matches))

    @bindings.add('end')
    def last(event):
        move(len(matches))

    @bindings.add('enter')
    def accept(event):
        if matches:
            event.app.exit(result=options[matches[pos]][0])

    @bindings.add('escape')
    def back(event):
        if term:
            update('')
        else:
            event.app.exit(result=None)

    @bindings.add('backspace')
    def erase(event):
        update(term[:-1])

    @bindings.add('c-u')
    def clear(event):
        update('')

    @bindings.add('c-c')
    def interrupt(event):
        event.app.exit(exception=KeyboardInterrupt())

    @bindings.add(Keys.Any)
    def search(event):
        data = event.data
        if data.isprintable() and len(term) + len(data) <= 120:
            update(term + data)

    def render_choices():
        if not matches:
            return [('class:hint', '  没有匹配项，按 Esc 或 Ctrl+U 清除筛选。')]
        return [('class:selected' if index == pos else '',
                 (' > ' if index == pos else '   ') + options[option][1] + '\n')
                for index, option in enumerate(matches)]

    choices = Window(FormattedTextControl(render_choices, focusable=True, get_cursor_position=lambda: Point(x=0,y=pos)),
                     always_hide_cursor=True, wrap_lines=False)
    operation = Frame(HSplit([
        Window(FormattedTextControl(lambda: [('class:query', ' 筛选：' + term), ('class:hint', f'  {len(matches)}/{len(options)} 项')]), height=1),
        choices,
    ]), title='选择操作' if header else '选项')
    if header:
        status = Window(FormattedTextControl(header.rstrip()), wrap_lines=True, width=Dimension(weight=5))
        side_by_side = VSplit([Frame(status, title='配置状态', width=Dimension(weight=5)), operation], padding=1)
        stacked = HSplit([Frame(Window(FormattedTextControl(header.rstrip()), wrap_lines=True), title='配置状态', height=Dimension(max=8)), operation])
        from prompt_toolkit.application import get_app
        body = DynamicContainer(lambda: side_by_side if get_app().output.get_size().columns >= 100 else stacked)
    else:
        body = operation
    root = HSplit([
        Window(FormattedTextControl([('class:title', '  '+title)]), height=1),
        body,
        Window(FormattedTextControl([('class:hint', ' ↑/↓ 选择 · Enter 确认 · Esc 返回 · 输入筛选 · Ctrl+U 清除')]), height=1),
    ])
    app = Application(layout=Layout(root, focused_element=choices), key_bindings=bindings, full_screen=True, style=STYLE, erase_when_done=True)
    # 不让可见 Esc 多等一秒；仍给正常方向键序列留出时间。
    app.ttimeoutlen = 0.1
    return app.run()
