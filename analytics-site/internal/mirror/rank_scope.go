package mirror

import(
 "encoding/json"
 "errors"
 "strconv"
)

// Scope is applied AFTER the original window-wide success/error state is
// materialized. Filtering the input by group/channel here would change retry
// outcomes when a request crosses models, channels or groups.
type rankScope struct{
 TokenID int64
 GroupName *string
 ChannelID int64
 ChannelName *string
}
func(s rankScope) validate(dim string)error{
 validName:=func(v *string)bool{return v!=nil&&len(*v)<=512}
 switch dim{
 case "token-model":if s.TokenID>0&&s.GroupName==nil&&s.ChannelID==0&&s.ChannelName==nil{return nil}
 case "group-model":if s.TokenID==0&&validName(s.GroupName)&&s.ChannelID==0&&s.ChannelName==nil{return nil}
 case "channel-model":if s.TokenID==0&&s.GroupName==nil&&s.ChannelID>0&&validName(s.ChannelName){return nil}
 default:if s.TokenID==0&&s.GroupName==nil&&s.ChannelID==0&&s.ChannelName==nil{return nil}
 }
 return errors.New("invalid ranking drilldown scope")
}
func(s rankScope) predicate(dim string)string{
 switch dim{
 case "token-model":return " AND token_id="+strconv.FormatInt(s.TokenID,10)
 case "group-model":return " AND group_name="+quote(*s.GroupName)
 case "channel-model":return " AND channel_id="+strconv.FormatInt(s.ChannelID,10)+" AND channel_name="+quote(*s.ChannelName)
 }
 return ""
}
func(s rankScope) cacheSuffix(dim string)string{
 if dim=="token-model"{return strconv.FormatInt(s.TokenID,10)}
 if dim=="group-model"||dim=="channel-model"{b,_:=json.Marshal(s);return string(b)}
 return ""
}
func scopedRankDimension(dim string)bool{return dim=="token-model"||dim=="group-model"||dim=="channel-model"}
