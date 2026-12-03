package mirror

import (
 "context"
 "encoding/hex"
 "encoding/xml"
 "errors"
 "fmt"
 "io"
 "net/http"
 "net/url"
 "path"
 "strings"
 "time"
)

var backupS3Client=&http.Client{CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
const cloudListLimit=100
const cloudListBodyLimit=2*1024*1024

type cloudBackupObject struct {
 Key string `json:"key" xml:"Key"`
 SnapshotID string `json:"snapshot_id" xml:"-"`
 Format string `json:"format" xml:"-"`
 Size int64 `json:"bytes" xml:"Size"`
 Modified string `json:"modified" xml:"LastModified"`
 ETag string `json:"etag,omitempty" xml:"ETag"`
}
type cloudBackupList struct {
 Objects []cloudBackupObject `json:"objects"`
 NextMarker string `json:"next_marker,omitempty"`
 TargetID string `json:"target_id"`
}
func backupPrefix(c BackupConfig)string{
 if c.S3Prefix==""{return "snapshots/"}
 return strings.Trim(c.S3Prefix,"/")+"/snapshots/"
}
func cloudBackupSnapshot(c BackupConfig,key string)(string,bool){
 id,_,_,ok:=cloudBackupKind(c,key);return id,ok
}
func cloudBackupKind(c BackupConfig,key string)(id,backupID,format string,ok bool){
 if len(key)>1024||!strings.HasPrefix(key,backupPrefix(c)){return "","","",false}
 parts:=strings.Split(strings.TrimPrefix(key,backupPrefix(c)),"/")
 if len(parts)!=2||!validBackupSnapshotID(parts[0]){return "","","",false}
 p:="analytics-site-"+parts[0]+"-backup-"
 name:=parts[1]
 suffix:=".tar.gz";format="archive"
 if strings.HasSuffix(name,".objects.json"){suffix=".objects.json";format="objects"}
 if !strings.HasPrefix(name,p)||!strings.HasSuffix(name,suffix){return "","","",false}
 digits:=strings.TrimSuffix(strings.TrimPrefix(name,p),suffix)
 if len(digits)!=19{return "","","",false}
 for _,r:=range digits{if r<'0'||r>'9'{return "","","",false}}
 return parts[0],"backup-"+digits,format,true
}
// AWS percent encoding differs from form encoding: use %20, never '+'.
func awsEscape(v string)string{return strings.ReplaceAll(url.QueryEscape(v),"+","%20")}
func backupS3URL(c BackupConfig,key string)(*url.URL,error){
 if c.Target!="s3"{return nil,errors.New("cloud backup target not configured")}
 if e:=c.Validate();e!=nil{return nil,e}
 u,e:=url.Parse(c.S3Endpoint);if e!=nil{return nil,e}
 base:=strings.TrimRight(u.Path,"/")
 if c.S3PathStyle{base+="/"+c.S3Bucket}else{u.Host=c.S3Bucket+"."+u.Host}
 u.Path=base+"/"+key
 if u.Path==""{u.Path="/"}
 segments:=strings.Split(u.Path,"/")
 for i,v:=range segments{segments[i]=awsEscape(v)}
 u.RawPath=strings.Join(segments,"/")
 return u,nil
}
func signedBackupRead(ctx context.Context,c BackupConfig,u *url.URL)(*http.Response,error){
 req,e:=http.NewRequestWithContext(ctx,http.MethodGet,u.String(),nil);if e!=nil{return nil,e}
 empty:=hex.EncodeToString(sha256Bytes(nil))
 req.Header.Set("x-amz-content-sha256",empty);signAWSRequest(req,c,empty,time.Now().UTC())
 resp,e:=backupS3Client.Do(req);if e!=nil{return nil,errors.New("cloud backup request failed")}
 if resp.StatusCode!=http.StatusOK{resp.Body.Close();return nil,fmt.Errorf("cloud backup HTTP %d",resp.StatusCode)}
 return resp,nil
}
func listCloudBackups(ctx context.Context,c BackupConfig,marker string)(cloudBackupList,error){
 result:=cloudBackupList{Objects:[]cloudBackupObject{},TargetID:backupDeleteTargetID(c)}
 if len(marker)>2048||strings.ContainsAny(marker,"\x00\r\n")||(marker!=""&&!strings.HasPrefix(marker,backupPrefix(c))){return result,errors.New("invalid cloud listing marker")}
 u,e:=backupS3URL(c,"");if e!=nil{return result,e}
 // ListObjects v1 marker contract works with COS GET Bucket and S3.
 q:=url.Values{"prefix":{backupPrefix(c)},"max-keys":{"100"}}
 if marker!=""{q.Set("marker",marker)}
 u.RawQuery=strings.ReplaceAll(q.Encode(),"+","%20")
 resp,e:=signedBackupRead(ctx,c,u);if e!=nil{return result,e};defer resp.Body.Close()
 data,e:=io.ReadAll(io.LimitReader(resp.Body,cloudListBodyLimit+1))
 if e!=nil||len(data)>cloudListBodyLimit{return result,errors.New("invalid cloud listing body")}
 var page struct{
  XMLName xml.Name `xml:"ListBucketResult"`
  Contents []cloudBackupObject `xml:"Contents"`
  Truncated bool `xml:"IsTruncated"`
  NextMarker string `xml:"NextMarker"`
 }
 if e=xml.Unmarshal(data,&page);e!=nil||len(page.Contents)>cloudListLimit{return result,errors.New("invalid cloud listing response")}
 for _,o:=range page.Contents{
  if id,_,format,ok:=cloudBackupKind(c,o.Key);ok&&o.Size>0&&o.Size<=maxBackupArchiveSize&&(format!="objects"||o.Size<=maxBackupManifestSize){
   o.SnapshotID=id;o.Format=format;result.Objects=append(result.Objects,o)
  }
 }
 if page.Truncated{
  next:=page.NextMarker
  if next==""&&len(page.Contents)>0{next=page.Contents[len(page.Contents)-1].Key}
  if next==""||next<=marker||len(next)>2048||!strings.HasPrefix(next,backupPrefix(c)){return result,errors.New("cloud listing did not advance")}
  result.NextMarker=next
 }
 return result,nil
}
func openCloudBackup(ctx context.Context,c BackupConfig,key string)(io.ReadCloser,string,error){
 id,_,format,ok:=cloudBackupKind(c,key);if !ok||format!="archive"||path.Clean(key)!=key{return nil,"",errors.New("invalid cloud backup object")}
 u,e:=backupS3URL(c,key);if e!=nil{return nil,"",e}
 resp,e:=signedBackupRead(ctx,c,u);if e!=nil{return nil,"",e}
 if resp.ContentLength>maxBackupArchiveSize{resp.Body.Close();return nil,"",errBackupArchiveLimit}
 return resp.Body,id,nil
}
