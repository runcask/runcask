"""Use only the test JVM and temporary accounts made by TestTradeRoundTrip."""
import sys, urllib.request as http, urllib.parse as parse, json, re, time, base64
assert re.fullmatch(r'127\.0\.0\.1:\d+', sys.argv[1])
origin = 'http://' + sys.argv[1]
password = sys.stdin.read()
client = http.build_opener(http.ProxyHandler({}))
def api(path, user='', method='GET', payload=None, mime='application/json'):
    data = payload if isinstance(payload, bytes) else json.dumps(payload).encode() if payload is not None else None
    request = http.Request(origin + path, data, method=method, headers={'Content-Type':mime})
    if user:
        request.add_header('Authorization', 'Bearer ' + user)
    with client.open(request, timeout=12) as response:
        result = json.load(response)
    assert result['code'] == 200, (method, path, result.get('code'))
    return result

def login(name):
    token = api('/login', method='POST', payload=dict(username='qa'+name,password=password))['token']
    assert api('/getInfo',token)['user']['userName']=='qa'+name
    return token

seller,buyer,operator = (login(n) for n in ('seller','buyer','operator'))
assert len(set([seller,buyer,operator]))==3
print('separate sessions OK', flush=True)
def mine(title):
    return api('/trade/item/mine?title='+parse.quote(title),seller)['rows']
def add(title,image):
    api('/trade/item',seller,'POST',dict(title=title,description='临时商品',priceCents=4200,itemCondition=2,tradeType=10,categoryId=1,coverUrl=image))
    rows=mine(title)
    assert len(rows)==1
    return rows[0]['itemId']
pic=base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=')
def verify_image(path):
    assert path.startswith('/profile/')
    assert client.open(origin+parse.quote(path),timeout=6).read()==pic

title='本地验收耳机'
if sys.argv[2]=='trade':
    data='--p2a\r\nContent-Disposition: form-data; name="file"; filename="验收图.png"\r\nContent-Type: image/png\r\n\r\n'.encode()+pic+b'\r\n--p2a--\r\n'
    image=api('/common/upload',seller,'POST',data,'multipart/form-data; boundary=p2a')['fileName']
    verify_image(image)
    discard=add('临时待删商品',image)
    api('/trade/item/'+str(discard)+'/shelf/20',seller,'PUT')
    api('/trade/item/'+str(discard),seller,'DELETE')
    assert not mine('临时待删商品')
    item=add(title,image)
    api('/trade/item',seller,'PUT',dict(itemId=item,priceCents=3900))
    assert mine(title)[0]['priceCents']==3900
    api('/trade/item/audit',operator,'PUT',dict(itemId=item,auditStatus=1))
    assert api('/trade/item/onSale/'+str(item),buyer)['data']['priceCents']==3900
    print('upload, list, add, edit, off-shelf, remove, review OK',flush=True)
    order=api('/trade/order/create/'+str(item),buyer,'POST')['data']['orderNo']
    for actor,action in [(buyer,'pay'),(seller,'ship'),(buyer,'receive'),(operator,'settle')]:
        # DATETIME has second precision. Allow a tick for the zero-day test deadline.
        if action=='settle':
            time.sleep(1.1)
        api('/trade/order/'+order+'/'+action,actor,'POST')
        print(action,'OK',flush=True)
    api('/trade/evaluation/submit',buyer,'POST',dict(orderNo=order,rating=5,content='交易完成'))
    print('evaluation OK',flush=True)
row=mine(title)[0]
assert row['priceCents']==3900
verify_image(row['coverUrl'])
for token,role in [(buyer,'buyer'),(seller,'seller')]:
    orders=api('/trade/order/mine?role='+role,token)['rows']
    assert len(orders)==1 and orders[0]['status']==50 and orders[0]['amountCents']==3900
    api('/logout',token,'POST')
print(sys.argv[2],'orders, item and image verified')
