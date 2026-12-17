import { ObjectUtil } from '@/utils';

export class AllSetting {
  webListen = '';
  webDomain = '';
  webPort = 2053;
  webCertFile = '';
  webKeyFile = '';
  webBasePath = '/';
  brandName = 'PHOENIX';
  brandLogo = '';
  brandColor = '';
  brandTheme = 'default';
  sessionMaxAge = 360;
  trustedProxyCIDRs = '127.0.0.1/32,::1/128';
  panelOutbound = '';
  pageSize = 25;
  expireDiff = 0;
  trafficDiff = 0;
  resellerNotifTrafficWarningPercent = 80;
  resellerNotifTrafficCriticalPercent = 95;
  resellerNotifClientWarningPercent = 80;
  resellerNotifExpiryWarningDays = 7;
  resellerNotifInPanelEnable = true;
  resellerNotifTelegramEnable = true;
  remarkModel = '-io';
  datepicker: 'gregorian' | 'jalalian' = 'gregorian';
  panelAutoRestartEnable = false;
  panelAutoRestartCron = '0 0 4 * * *';
  tgBotEnable = false;
  tgBotToken = '';
  tgBotProxy = '';
  tgBotAPIServer = '';
  tgBotChatId = '';
  tgRunTime = '@daily';
  tgBotBackup = false;
  tgBotLoginNotify = true;
  tgBotUserReport = false;
  tgCpu = 80;
  tgLang = 'en-US';
  discordEnable = false;
  discordWebhookURL = '';
  discordBotToken = '';
  discordChannelId = '';
  discordLoginNotify = true;
  hasDiscordBotToken?: boolean;
  hasDiscordWebhookURL?: boolean;
  twoFactorEnable = false;
  twoFactorToken = '';
  xrayTemplateConfig = '';
  subEnable = true;
  subJsonEnable = false;
  subTitle = '';
  subSupportUrl = '';
  subProfileUrl = '';
  subAnnounce = '';
  subEnableRouting = false;
  subRoutingRules = '';
  subListen = '';
  subPort = 2096;
  subPath = '/sub/';
  subJsonPath = '/json/';
  subClashEnable = false;
  subClashPath = '/clash/';
  subSingboxEnable = false;
  subSingboxPath = '/singbox/';
  subOutlineEnable = false;
  subOutlinePath = '/outline/';
  subDomain = '';
  externalTrafficInformEnable = false;
  externalTrafficInformURI = '';
  restartXrayOnClientDisable = true;
  subCertFile = '';
  subKeyFile = '';
  subUpdates = 12;
  subEncrypt = true;
  subShowInfo = true;
  subEmailInRemark = true;
  subStatusNode = false;
  subExpiredNotice = '';
  subURI = '';
  subJsonURI = '';
  subClashURI = '';
  subSingboxURI = '';
  subOutlineURI = '';
  subClashEnableRouting = false;
  subClashRules = '';
  subJsonMux = '';
  subJsonRules = '';
  subJsonFinalMask = '';
  subThemeDir = '';
  subBrandName = '';
  subBrandLogo = '';
  subBrandColor = '';
  subBrandTheme = 'default';

  timeLocation = 'Local';

  ldapEnable = false;
  ldapHost = '';
  ldapPort = 389;
  ldapUseTLS = false;
  ldapBindDN = '';
  ldapPassword = '';
  ldapBaseDN = '';
  ldapUserFilter = '(objectClass=person)';
  ldapUserAttr = 'mail';
  ldapVlessField = 'vless_enabled';
  ldapSyncCron = '@every 1m';
  ldapFlagField = '';
  ldapTruthyValues = 'true,1,yes,on';
  ldapInvertFlag = false;
  ldapInboundTags = '';
  ldapAutoCreate = false;
  ldapAutoDelete = false;
  ldapDefaultTotalGB = 0;
  ldapDefaultExpiryDays = 0;
  ldapDefaultLimitIP = 0;

  cloudBackupEnable = false;
  cloudBackupProvider = 's3';
  cloudBackupEndpoint = '';
  cloudBackupRegion = 'auto';
  cloudBackupBucket = '';
  cloudBackupPrefix = 'phoenix-backups/';
  cloudBackupAccessKey = '';
  cloudBackupSecretKey = '';
  cloudBackupIntervalHours = 12;
  cloudBackupRetention = 14;

  outboundWatchdogEnable = false;
  outboundWatchdogTags = '';
  outboundWatchdogIntervalSec = 120;
  outboundWatchdogFailThreshold = 2;

  checkoutEnable = false;
  checkoutCurrency = 'USD';
  checkoutPricePerGB = 0;
  checkoutPricePerMonth = 0;
  checkoutGatewayURL = '';
  checkoutPayInfo = '';

  hasTgBotToken = false;
  hasTwoFactorToken = false;
  hasLdapPassword = false;
  hasApiToken = false;
  hasWarpSecret = false;
  hasNordSecret = false;
  hasCloudBackupAccessKey = false;
  hasCloudBackupSecretKey = false;
  hasCloudBackupEndpointSecret = false;

  constructor(data?: unknown) {
    if (data != null) {
      ObjectUtil.cloneProps(this, data);
    }
    const cpu = Math.round(Number(this.tgCpu));
    this.tgCpu = Number.isFinite(cpu) ? Math.min(100, Math.max(0, cpu)) : 80;
  }

  equals(other: AllSetting): boolean {
    return ObjectUtil.equals(this, other);
  }
}
