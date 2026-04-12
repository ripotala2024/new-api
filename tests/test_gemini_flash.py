"""
测试脚本：通过 OpenAI 兼容协议调用 gemini-3.1-flash-image-preview 生成图像
必须使用 stream=True，非流式模式下图像生成请求不返回
循环生成 100 张不同风格的测试图片
"""

import base64
import json
import os
import re
import time
import requests
from dotenv import load_dotenv

# 从 tests/.env 加载配置
load_dotenv(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".env"))
API_KEY = os.getenv("API_KEY")
BASE_URL = os.getenv("BASE_URL")
MODEL = os.getenv("MODEL", "gemini-3.1-flash-image-preview")
CHANNEL_NAME = os.getenv("CHANNEL_NAME", "default")
OUTPUT_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), CHANNEL_NAME)

# 100 条风格各异的图像生成提示词
PROMPTS = [
    # 动物 (1-15)
    "一只橘猫在樱花树下打盹，水彩风格",
    "一只柴犬穿着宇航服漂浮在太空中，数字艺术风格",
    "一群企鹅在南极冰川上排队滑冰，卡通风格",
    "一只猫头鹰戴着博士帽在图书馆看书，油画风格",
    "一条锦鲤在荷花池中跃出水面，中国工笔画风格",
    "一只北极熊在冰山上弹吉他，波普艺术风格",
    "一只蝴蝶停在机械齿轮花朵上，蒸汽朋克风格",
    "一只狐狸在秋天的枫叶林中奔跑，印象派风格",
    "一只猫咪坐在月亮上钓鱼，梦幻插画风格",
    "一只鹦鹉在热带雨林中展翅飞翔，超写实风格",
    "一只兔子在蘑菇屋前喝下午茶，童话绘本风格",
    "一只老虎在竹林中漫步，浮世绘风格",
    "一只海豚跃出彩虹色的海面，矢量插画风格",
    "一只猫和一只狗一起看夕阳，剪影风格",
    "一只独角兽在星空草原上奔跑，奇幻概念艺术风格",
    # 风景 (16-30)
    "富士山下的樱花大道，日式动漫风格",
    "赛博朋克风格的未来城市夜景，霓虹灯倒映在雨水中",
    "一座漂浮在云端的中式古城，仙侠风格",
    "北欧峡湾的极光之夜，写实摄影风格",
    "撒哈拉沙漠中的绿洲，航拍视角，超广角风格",
    "威尼斯运河的日落，莫奈印象派风格",
    "一条蜿蜒的山间小路通向远方的灯塔，水墨画风格",
    "冰岛黑沙滩上的冰块，极简摄影风格",
    "热带海岛的水下珊瑚礁世界，明亮色彩风格",
    "秋天的京都红叶庭院，日式禅意风格",
    "一片薰衣草花田延伸到地平线，梦幻柔焦风格",
    "暴风雨中的灯塔，戏剧性光影风格",
    "雪山脚下的温泉小镇，吉卜力动画风格",
    "一条铁路穿过金色的白桦林，胶片摄影风格",
    "月球表面远眺地球升起，科幻写实风格",
    # 美食 (31-40)
    "一碗热气腾腾的日式拉面，食物摄影风格",
    "法式马卡龙塔搭配鲜花装饰，ins美食风格",
    "一杯拿铁咖啡上的猫咪拉花，特写微距风格",
    "中式火锅大餐俯拍图，暖色调美食摄影",
    "一盘精致的寿司拼盘，日式料理摄影风格",
    "巧克力熔岩蛋糕切开的瞬间，慢动作捕捉风格",
    "街头小吃摊的烤串，烟火气纪实摄影风格",
    "一杯珍珠奶茶的横截面，产品广告风格",
    "意大利披萨从烤炉中取出，芝士拉丝特写",
    "水果拼盘摆成花朵形状，俯拍平铺风格",
    # 建筑 (41-55)
    "一座树屋城堡隐藏在巨大的榕树中，奇幻风格",
    "未来火星殖民地的穹顶建筑，硬科幻概念设计",
    "一座废弃的哥特式教堂被藤蔓覆盖，暗黑美学风格",
    "中国徽派建筑的白墙黛瓦，水墨写意风格",
    "一座水晶宫殿矗立在冰湖之上，冰雪奇缘风格",
    "东京涩谷十字路口的雨夜，赛博朋克摄影风格",
    "一座巨大的图书馆内部，巴洛克风格穹顶",
    "沙漠中的未来主义太阳能城市，建筑概念设计",
    "一座长满苔藓的石桥跨越溪流，田园牧歌风格",
    "海底玻璃穹顶餐厅，鱼群环绕，科幻风格",
    "一排彩色的北欧木屋沿着海岸线排列，明信片风格",
    "废墟中生长出巨大的机械树，后启示录风格",
    "一座旋转楼梯从地面延伸到云端，超现实主义风格",
    "古罗马斗兽场在满月下的夜景，戏剧性光影",
    "一座日式茶室坐落在竹林深处，侘寂美学风格",
    # 人物/角色 (56-70)
    "一位赛博朋克风格的女黑客在全息屏幕前工作",
    "一位老渔夫在夕阳下收网，油画肖像风格",
    "一位穿着汉服的少女在桃花林中弹古琴",
    "一位宇航员在外星球的紫色沙漠中行走",
    "一位蒸汽朋克风格的发明家在工作室中组装机器",
    "一位武士在雨中拔刀的瞬间，黑白水墨风格",
    "一位精灵弓箭手站在巨树枝头俯瞰森林",
    "一位街头艺人在巴黎街头拉小提琴，素描风格",
    "一位炼金术士在烛光下研究魔法书，暗色调油画",
    "一位机器人咖啡师在未来咖啡馆中制作咖啡",
    "一位小女孩牵着气球走在星空下的田野中",
    "一位海盗船长站在船头眺望远方，冒险风格",
    "一位忍者在月光下的屋顶上奔跑，动漫风格",
    "一位老奶奶在花园中浇花，温馨水彩风格",
    "一位DJ在霓虹灯下的派对中打碟，动态模糊风格",
    # 科幻/奇幻 (71-85)
    "一艘巨大的飞船穿越小行星带，太空歌剧风格",
    "一扇通往另一个维度的传送门在森林中打开",
    "一座漂浮的水晶岛屿，瀑布从边缘倾泻而下",
    "一条中国龙盘旋在暴风雨的云层中，史诗风格",
    "时间静止的城市街道，雨滴悬浮在空中",
    "一个巨大的机械钟表内部结构，微缩世界风格",
    "一片发光的蘑菇森林，生物发光奇幻风格",
    "一座被巨大藤蔓缠绕的废弃摩天大楼",
    "一个水下文明的城市全景，亚特兰蒂斯风格",
    "一只凤凰从火焰中重生，史诗奇幻风格",
    "一个微缩世界藏在一个玻璃瓶中，微距风格",
    "平行宇宙的裂缝出现在城市上空，科幻概念艺术",
    "一座由书本堆砌而成的巨大城堡，超现实风格",
    "一个巨大的沙漏中流淌着星辰，宇宙奇幻风格",
    "一棵世界树连接天空与大地，北欧神话风格",
    # 创意/抽象 (86-100)
    "音乐可视化：一首爵士乐变成流动的色彩，抽象艺术",
    "四季在同一棵树上同时呈现，分割构图风格",
    "一本打开的书中飞出各种故事角色，立体书风格",
    "一个由齿轮和弹簧组成的机械心脏，工业美学风格",
    "一幅画中画中画的无限递归场景，埃舍尔风格",
    "白天和黑夜在同一画面中对半分割，对比风格",
    "一滴水珠中倒映出整个城市，微距超现实风格",
    "由无数小猫组成的巨大猫脸马赛克，像素艺术风格",
    "一架钢琴的琴键变成了黑白相间的城市天际线",
    "一个人的剪影中填满了星空和银河",
    "由鲜花组成的人脸肖像，阿尔钦博托风格",
    "一条河流从画框中流出到桌面上，超现实主义",
    "由代码字符组成的数字山水画，程序员艺术风格",
    "一个巨大的眼睛中倒映出整个宇宙，超现实风格",
    "所有颜色在画布中心爆炸扩散，抽象表现主义风格",
]


MAX_RETRIES = int(os.getenv("MAX_RETRIES", "3"))
RETRY_BACKOFF = 5  # 首次重试等待秒数，后续指数递增


def _is_retryable(status_code):
    """判断 HTTP 状态码是否值得重试（5xx / Cloudflare 特殊码）"""
    return status_code >= 500 or status_code in (429, 408)


def generate_image(prompt, index, total):
    """调用 API 生成单张图片，带自动重试，返回成功保存的图片数"""
    print(f"\n[{index}/{total}] {prompt}")

    for attempt in range(1, MAX_RETRIES + 1):
        if attempt > 1:
            wait = RETRY_BACKOFF * (2 ** (attempt - 2))
            print(f"  第 {attempt}/{MAX_RETRIES} 次重试，等待 {wait}s...")
            time.sleep(wait)
        else:
            print("  请求中...")

        try:
            resp = requests.post(
                f"{BASE_URL}/chat/completions",
                headers={
                    "Content-Type": "application/json",
                    "Authorization": f"Bearer {API_KEY}",
                },
                json={
                    "model": MODEL,
                    "messages": [
                        {"role": "user", "content": prompt}
                    ],
                    "response_modalities": ["image", "text"],
                    "stream": True,
                },
                stream=True,
                timeout=(10, 300),
            )
        except requests.RequestException as e:
            print(f"  请求异常: {e}")
            if attempt < MAX_RETRIES:
                continue
            return 0

        if resp.status_code != 200:
            print(f"  HTTP {resp.status_code}: {resp.text[:200]}")
            if _is_retryable(resp.status_code) and attempt < MAX_RETRIES:
                continue
            return 0

        # 从 SSE 流中拼接完整内容
        content = ""
        model = ""
        try:
            for line in resp.iter_lines(decode_unicode=True):
                if not line or not line.startswith("data: "):
                    continue
                data_str = line[6:]
                if data_str == "[DONE]":
                    break
                try:
                    chunk = json.loads(data_str)
                except json.JSONDecodeError:
                    continue
                if not model and chunk.get("model"):
                    model = chunk["model"]
                choices = chunk.get("choices", [])
                if not choices:
                    continue
                delta = choices[0].get("delta", {})
                if delta.get("content"):
                    content += delta["content"]
        except requests.RequestException as e:
            print(f"  流读取异常: {e}")
            if attempt < MAX_RETRIES:
                continue
            return 0

        # 提取 markdown 内嵌的 base64 图片
        images = re.findall(r"data:image/[^;]+;base64,[A-Za-z0-9+/=]+", content)
        if not images:
            print(f"  未返回图片，回复: {content[:100]}")
            if attempt < MAX_RETRIES:
                continue
            return 0

        saved = 0
        for i, data_url in enumerate(images):
            _, b64data = data_url.split(",", 1)
            img_bytes = base64.b64decode(b64data)
            suffix = f"_{i}" if len(images) > 1 else ""
            filepath = os.path.join(OUTPUT_DIR, f"output_{index:03d}{suffix}.jpg")
            with open(filepath, "wb") as f:
                f.write(img_bytes)
            print(f"  已保存: {filepath} ({len(img_bytes)} bytes)")
            saved += 1

        text = re.sub(r"!\[.*?\]\(data:image/[^)]+\)", "", content).strip()
        if text:
            print(f"  文本: {text[:100]}")

        return saved

    return 0


def main():
    if not API_KEY or not BASE_URL:
        print("错误: 请在 tests/.env 中配置 API_KEY、BASE_URL 和 CHANNEL_NAME")
        return

    os.makedirs(OUTPUT_DIR, exist_ok=True)

    total = len(PROMPTS)
    print(f"=== 图像生成测试 ===")
    print(f"API: {BASE_URL}")
    print(f"共 {total} 条提示词，图片保存到 {OUTPUT_DIR}")

    success = 0
    fail = 0
    for i, prompt in enumerate(PROMPTS, 1):
        count = generate_image(prompt, i, total)
        if count > 0:
            success += 1
        else:
            fail += 1

    print(f"\n=== 测试完成 ===")
    print(f"成功: {success} | 失败: {fail} | 总计: {total}")


if __name__ == "__main__":
    main()
