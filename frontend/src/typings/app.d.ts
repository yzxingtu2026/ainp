/** The global namespace for the app */
declare namespace App {
  /** Theme namespace */
  namespace Theme {
    type ColorPaletteNumber = import('@sa/color').ColorPaletteNumber;

    /** NaiveUI theme overrides that can be specified in preset */
    type NaiveUIThemeOverride = import('naive-ui').GlobalThemeOverrides;

    /** Submenu display style knobs shared by both layout modes */
    interface ThemeSubmenuStyle {
      /** Whether submenu items render icons (top-level tabs/entries always keep icons) */
      showIcons: boolean;
      /** Whether group titles render icons, independent from submenu item icons */
      showGroupIcons: boolean;
      /** Whether groups render as collapsible directories instead of always-open sections */
      collapsibleGroups: boolean;
      /** Whether submenu leaf items render in a compact two-column grid */
      twoColumn: boolean;
    }

    /** Theme setting */
    interface ThemeSetting {
      /** Theme scheme */
      themeScheme: UnionKey.ThemeScheme;
      /** grayscale mode */
      grayscale: boolean;
      /** colour weakness mode */
      colourWeakness: boolean;
      /** Whether to recommend color */
      recommendColor: boolean;
      /** Theme color */
      themeColor: string;
      /** Theme radius */
      themeRadius: number;
      /** Other color */
      otherColor: OtherColor;
      /** Whether info color is followed by the primary color */
      isInfoFollowPrimary: boolean;
      /** Layout */
      layout: {
        /** Layout mode */
        mode: UnionKey.ThemeLayoutMode;
        /** Scroll mode */
        scrollMode: UnionKey.ThemeScrollMode;
        /** Submenu display style, stored per layout mode */
        submenu: Record<UnionKey.ThemeLayoutMode, ThemeSubmenuStyle>;
      };
      /** Page */
      page: {
        /** Whether to show the page transition */
        animate: boolean;
        /** Page animate mode */
        animateMode: UnionKey.ThemePageAnimateMode;
      };
      /** Header */
      header: {
        /** Header height */
        height: number;
        /** Header breadcrumb */
        breadcrumb: {
          /** Whether to show the breadcrumb */
          visible: boolean;
          /** Whether to show the breadcrumb icon */
          showIcon: boolean;
        };
        /** Multilingual */
        multilingual: {
          /** Whether to show the multilingual */
          visible: boolean;
        };
        globalSearch: {
          /** Whether to show the GlobalSearch */
          visible: boolean;
        };
      };
      /** Tab */
      tab: {
        /** Whether to show the tab */
        visible: boolean;
        /**
         * Whether to cache the tab
         *
         * If cache, the tabs will get from the local storage when the page is refreshed
         */
        cache: boolean;
        /** Tab height */
        height: number;
        /** Tab mode */
        mode: UnionKey.ThemeTabMode;
        /** Whether to close tab by middle click */
        closeTabByMiddleClick: boolean;
      };
      /** Fixed header and tab */
      fixedHeaderAndTab: boolean;
      /** Sider */
      sider: {
        /** Inverted sider */
        inverted: boolean;
        /** Sider width */
        width: number;
        /** Collapsed sider width */
        collapsedWidth: number;
        /** Whether to auto select the first submenu when a top-level tab is clicked */
        autoSelectFirstMenu: boolean;
      };
      /** Footer */
      footer: {
        /** Whether to show the footer */
        visible: boolean;
        /** Whether fixed the footer */
        fixed: boolean;
        /** Footer height */
        height: number;
        /** Whether float the footer to the right when the layout is 'top-hybrid-header-first' */
        right: boolean;
      };
      /** Watermark */
      watermark: {
        /** Whether to show the watermark */
        visible: boolean;
        /** Watermark text */
        text: string;
        /** Whether to use user name as watermark text */
        enableUserName: boolean;
        /** Whether to use current time as watermark text */
        enableTime: boolean;
        /** Time format for watermark text */
        timeFormat: string;
      };
      /** define some theme settings tokens, will transform to css variables */
      tokens: {
        light: ThemeSettingToken;
        dark?: {
          [K in keyof ThemeSettingToken]?: Partial<ThemeSettingToken[K]>;
        };
      };
    }

    interface OtherColor {
      info: string;
      success: string;
      warning: string;
      error: string;
    }

    interface ThemeColor extends OtherColor {
      primary: string;
    }

    type ThemeColorKey = keyof ThemeColor;

    type ThemePaletteColor = {
      [key in ThemeColorKey | `${ThemeColorKey}-${ColorPaletteNumber}`]: string;
    };

    type BaseToken = Record<string, Record<string, string>>;

    interface ThemeSettingTokenColor {
      /** the progress bar color, if not set, will use the primary color */
      nprogress?: string;
      container: string;
      layout: string;
      inverted: string;
      'base-text': string;
    }

    interface ThemeSettingTokenBoxShadow {
      header: string;
      sider: string;
      tab: string;
    }

    interface ThemeSettingToken {
      colors: ThemeSettingTokenColor;
      boxShadow: ThemeSettingTokenBoxShadow;
    }

    type ThemeTokenColor = ThemePaletteColor & ThemeSettingTokenColor;

    /** Theme token CSS variables */
    type ThemeTokenCSSVars = {
      colors: ThemeTokenColor & { [key: string]: string };
      boxShadow: ThemeSettingTokenBoxShadow & { [key: string]: string };
    };
  }

  /** Global namespace */
  namespace Global {
    type VNode = import('vue').VNode;
    type RouteLocationNormalizedLoaded = import('vue-router').RouteLocationNormalizedLoaded;
    type RouteKey = import('@elegant-router/types').RouteKey;
    type RouteMap = import('@elegant-router/types').RouteMap;
    type RoutePath = import('@elegant-router/types').RoutePath;
    type LastLevelRouteKey = import('@elegant-router/types').LastLevelRouteKey;

    /** The router push options */
    type RouterPushOptions = {
      query?: Record<string, string>;
      params?: Record<string, string>;
      force?: boolean;
    };

    /** The global header props */
    interface HeaderProps {
      /** Whether to show the logo */
      showLogo?: boolean;
      /** Whether to show the menu toggler */
      showMenuToggler?: boolean;
      /** Whether to show the menu */
      showMenu?: boolean;
    }

    /** The global menu */
    type Menu = {
      /**
       * The menu key
       *
       * Equal to the route key
       */
      key: string;
      /** The menu label */
      label: string;
      /** The menu i18n key */
      i18nKey?: I18n.I18nKey | null;
      /** The route key */
      routeKey: RouteKey;
      /** The route path */
      routePath: RoutePath;
      /** The menu icon */
      icon?: () => VNode;
      /** The menu zone used for top-level grouping and ordering */
      zone?: UnionKey.MenuZone;
      /** The menu children */
      children?: Menu[];
    };

    type Breadcrumb = Omit<Menu, 'children'> & {
      options?: Breadcrumb[];
    };

    /** Tab route */
    type TabRoute = Pick<RouteLocationNormalizedLoaded, 'name' | 'path' | 'meta'> &
      Partial<Pick<RouteLocationNormalizedLoaded, 'fullPath' | 'query' | 'matched'>>;

    /** The global tab */
    type Tab = {
      /** The tab id */
      id: string;
      /** The tab label */
      label: string;
      /**
       * The new tab label
       *
       * If set, the tab label will be replaced by this value
       */
      newLabel?: string;
      /**
       * The old tab label
       *
       * when reset the tab label, the tab label will be replaced by this value
       */
      oldLabel?: string;
      /** The tab route key */
      routeKey: LastLevelRouteKey;
      /** The tab route path */
      routePath: RouteMap[LastLevelRouteKey];
      /** The tab route full path */
      fullPath: string;
      /** The tab fixed index */
      fixedIndex?: number | null;
      /**
       * Tab icon
       *
       * Iconify icon
       */
      icon?: string;
      /**
       * Tab local icon
       *
       * Local icon
       */
      localIcon?: string;
      /** I18n key */
      i18nKey?: I18n.I18nKey | null;
    };

    /** Form rule */
    type FormRule = import('naive-ui').FormItemRule;

    /** The global dropdown key */
    type DropdownKey = 'closeCurrent' | 'closeOther' | 'closeLeft' | 'closeRight' | 'closeAll' | 'pin' | 'unpin';
  }

  /**
   * I18n namespace
   *
   * Locales type
   */
  namespace I18n {
    type RouteKey = import('@elegant-router/types').RouteKey;

    type LangType = 'en-US' | 'zh-CN';

    type LangOption = {
      label: string;
      key: LangType;
    };

    type I18nRouteKey = Exclude<RouteKey, 'root' | 'not-found'>;

    type FormMsg = {
      required: string;
      invalid: string;
    };

    type Schema = {
      workflow: {
        iterationFocus: string;
        iterationControl: string;
        iterationEntry: string;
        iterationEmptyTitle: string;
        iterationEmptyHint: string;
        iterationNested: string;
        iterationTerminalOnly: string;
        iterationPlacement: string;
        iterationDeleted: string;
        iterationMoveOut: string;
        iterationMoveOne: string;
        iterationItem: string;
        iterationIndex: string;
        aggregateAddGroup: string;
        aggregateRemoveGroup: string;
        aggregateAddSource: string;
        aggregateUp: string;
        aggregateDown: string;
        aggregateNameInvalid: string;
        aggregateSourcesRequired: string;
        aggregateSummary: string;
        aggregateMatched: string;
        aggregateAllNull: string;
        aggregateSkipped: string;
        iterationInput: string;
        iterationOutput: string;
        iterationCollect: string;
        iterationFlatten: string;
        iterationFirst: string;
        iterationLast: string;
        iterationVariables: string;
        iterationNullable: string;
        iterationInitial: string;
        iterationInitialSource: string;
        iterationExport: string;
        iterationAddVariable: string;
        iterationConfigureOutput: string;
        iterationOutputHint: string;
        iterationAddOutput: string;
        iterationChooseBodyOutput: string;
        iterationOutputName: string;
        iterationTarget: string;
        iterationOperationLabel: string;
        iterationValueSource: string;
        iterationLiteralValue: string;
        iterationOperation: {
          set: string;
          concat: string;
          add: string;
          subtract: string;
          merge: string;
          append: string;
          extend: string;
          clear: string;
        };
        iterationLimit: string;
        iterationError: string;
        iterationSkip: string;
        iterationFail: string;
        iterationInputInvalid: string;
        iterationOutputInvalid: string;
        iterationPolicyInvalid: string;
        iterationBodyInvalid: string;
        iterationEntryInvalid: string;
        iterationPorts: string;
        iterationRounds: string;
        iterationRound: string;
        iterationPlaceholder: string;
        iterationSkipped: string;
        iterationBroken: string;
        iterationContinued: string;
        iterationCompleted: string;
        iterationPending: string;
        iterationInputLength: string;
        iterationExecuted: string;
        nodeDebug: string;
        nodeDebugWarning: string;
        nodeDebugPrefill: string;
        nodeDebugNoHistory: string;
        nodeDebugDuration: string;
        nodeDescription: string;
        renameNode: string;
        editDescription: string;
        editNodeMeta: string;
        fieldReference: string;
        duplicateNode: string;
        copySuffix: string;
        deleteNode: string;
        moreNodeActions: string;
        copyNodeId: string;
        nodeIdCopied: string;
        debugInfo: string;
        inspector: string;
        inspectorEmpty: string;
        startedAt: string;
        finishedAt: string;
        expand: string;
        collapse: string;
        timelineFailed: string;
        noNodes: string;
        followRun: string;
        followRunPaused: string;
        runningProgress: string;
        statusQueued: string;
        statusRunning: string;
        statusSucceeded: string;
        statusFailed: string;
        statusSkipped: string;
        statusCancelled: string;
        runFailedToast: string;
        resultPanel: {
          expand: string;
          collapse: string;
          history: string;
          debugTitle: string;
          run: string;
          sourceDebug: string;
          sourceDraft: string;
          sourcePublished: string;
          skipped: string;
          mediaFallback: string;
          copyOriginal: string;
          originalCopied: string;
          openViewer: string;
          copyPath: string;
          videoThumb: string;
        };
        draftRun: string;
        draftRunBadge: string;
        draftRunPill: string;
        draftRunWarning: string;
        draftRunConfirm: string;
        draftRunUnavailable: string;
        sourceFilter: string;
        source_manual: string;
        source_workflow: string;
        source_assistant: string;
        source_action_event: string;
        source_draft_debug: string;
        source_node_debug: string;
        today: string;
        yesterday: string;
        runSubtitle: string;
        runDetail: string;
        selectRunHint: string;
        noRunHint: string;
        copyRunId: string;
        runIdCopied: string;
        publishedVersion: string;

        canvas: string;
        runs: string;
        paletteTitle: string;
        paletteExpand: string;
        paletteCollapse: string;
        quickAddTitle: string;
        handleQuickAdd: string;
        previewConnector: string;
        connectorCode: string;
        connectorKind: string;
        endpoint: string;
        specURL: string;
        uploadSpec: string;
        credentialName: string;
        snapshotVersion: string;
        specTooLarge: string;
        connectors: string;
        code: string;
        name: string;
        enabled: string;
        latest: string;
        edit: string;
        create: string;
        confirmDelete: string;
        rename: string;
        renameConflict: string;
        renameFailed: string;
        search: string;
        searchEmpty: string;
        actionNotRecommended: string;
        undo: string;
        redo: string;
        publish: string;
        draft: string;
        saving: string;
        unsaved: string;
        published: string;
        invalid: string;
        endTitle: string;
        endDuplicate: string;
        endOutgoing: string;
        endIncoming: string;
        endMappingInvalid: string;
        endFields: string;
        endFieldName: string;
        runOutput: string;
        invalidEdge: string;
        leave: string;
        source: string;
        run: string;
        input: string;
        output: string;
        nodeInput: string;
        cancel: string;
        nodes: string;
        noRun: string;
        save: string;
        error: string;
        unknownGraph: string;
        refresh: string;
        reload: string;
        runUnavailable: string;
        copilotChanges: string;
        openEditor: string;
        saveBeforeChat: string;
        waitForRun: string;
        remoteConflict: string;
        keepLocal: string;
        saveFailed: string;
        eventSource: string;
        eventSourceInvalid: string;
        eventFields: string;
        eventInputFields: string;
        eventOutputFields: string;
        eventResourceFields: string;
        eventFilters: string;
        eventFiltersHelp: string;
        eventMappingPath: string;
        eventFilterValue: string;
        eventPathInvalid: string;
        eventDuplicate: string;
        eventKeyDuplicate: string;
        eventValueTooLarge: string;
        eventValueInvalid: string;
        eventAddFilter: string;
        eventMapping: string;
        eventMappingEmpty: string;
        eventDefaultMapping: string;
        eventMappingKey: string;
        eventMappingPathRequired: string;
        eventKeyInvalid: string;
        eventKeyForbidden: string;
        eventNoDefaultMapping: string;
        eventDefaultMappingNotice: string;
        eventAddMapping: string;
        eventAllowWorkflow: string;
        structured: string;
        jsonMode: string;
        jsonInvalid: string;
        schemaUnsupported: string;
        addItem: string;
        manualFields: string;
        manualTypes: Record<'string' | 'number' | 'integer' | 'boolean' | 'object' | 'array', string>;
        manualType: string;
        manualTitle: string;
        manualRequired: string;
        manualDefault: string;
        manualDescription: string;
        manualCountMin: string;
        manualCountMax: string;
        manualMaxBytes: string;
        manualItems: string;
        manualSubfields: string;
        manualSubfieldAdd: string;
        manualKeyInvalid: string;
        manualTitleInvalid: string;
        manualMissing: string;
        addField: string;
        emptyArray: string;
        emptyObject: string;
        clearValue: string;
        moveUp: string;
        moveDown: string;
        runnerLabelsPlaceholder: string;
        runnerLabelsInvalid: string;
        runnerMatches: string;
        runnerNoMatch: string;
        keyLabel: string;
        duplicateKey: string;
        unset: string;
        noItems: string;
        typeMismatch: string;
        cardMore: string;
        cardOutput: string;
        outputSchema: string;
        pathCopied: string;
        copyFailed: string;
        bind: string;
        bindSuccess: string;
        autoBindSuccess: string;
        unbind: string;
        unbindSuccess: string;
        frameRatio: string;
        agentCustom: string;
        agentReference: string;
        agentKnowledge: string;
        agentKnowledgeHint: string;
        agentKnowledgeBound: string;
        agentKnowledgeMissing: string;
        agentExecution: string;
        agentModelStep: string;
        agentToolStep: string;
        agentLedger: string;
        agentCompactions: string;
        agentMeters: string;
        agentUnknown: string;
        agentKnowledgeUnused: string;
        agentKnowledgeEmpty: string;
        agentKnowledgeHit: string;
        agentMediaHint: string;
        agentMediaInvalid: string;
        agentSwitch: string;
        scriptOutputHint: string;
        agentOutputMode: string;
        agentText: string;
        agentStructured: string;
        agentLegacyOutput: string;
        agentRules: string;
        agentExample: string;
        agentInfer: string;
        agentInvalidOutput: string;
        agentJSON: string;
        agentObject: string;
        agentKey: string;
        agentDuplicate: string;
        agentNull: string;
        agentEmpty: string;
        agentMixed: string;
        agentRelease: string;
        agentInheritance: string;
        agentSystem: string;
        agentSupplement: string;
        agentFixed: string;
        agentTemplate: string;
        agentTimeout: string;
        agentLegacyTimeout: string;
        agentNoDeadline: string;
        agentTools: string;
        agentToolsHint: string;
        agentEffort: string;
        agentTemp: string;
        agentTopP: string;
        agentOutput: string;
        agentMissing: string;
        agentInvalidTools: string;
        agentInvalidOptions: string;
        agentMismatch: string;
        agentModelRequired: string;
        agentOff: string;
        agentLow: string;
        agentMedium: string;
        agentHigh: string;
        agentOutputHint: string;
        tenantModel: string;
        runtimeModel: string;
        mediaImage: string;
        mediaImages: string;
        mediaChoose: string;
        mediaVariable: string;
        mediaReplace: string;
        mediaExpired: string;
        generationReferences: string;
        mediaRole: Record<'first_frame' | 'last_frame' | 'reference_image', string>;
        mediaType: Record<'image' | 'images' | 'video' | 'videos' | 'audio' | 'audios' | 'file' | 'files', string>;
        mediaChooseMaterial: string;
        mediaInputHint: string;
        imageWidth: string;
        imageHeight: string;
        imageRatio: string;
        imageTier: string;
        imageOutput: string;
        imageCustom: string;
        imageNative: string;
        imageModelDefault: string;
        imageRecommend: string;
        imageInteger: string;
        imageWidthLimit: string;
        imageHeightLimit: string;
        imageStepLimit: string;
        imageRatioLimit: string;
        imagePixelLimit: string;
        imagePixelCount: string;
        imagePixels: string;
        imageLimits: string;
        mediaDetails: string;
        mediaLocate: string;
        mediaUnknown: string;
        mediaMissingNode: string;
        mediaModel: string;
        mediaRound: string;
        mediaUseSize: string;
        mediaCause: string;
        imageAdvanced: string;
        imageTemplate: string;
        imageChoices: string;
        videoElapsed: string;
        stageElapsed: string;
        stageHistory: string;
        stageRunning: string;
        videoUnknownHint: string;
        videoError: {
          submitUnknown: string;
          pollUnknown: string;
          interrupted: string;
          checkpointFailed: string;
          providerFailed: string;
          expired: string;
          cancelled: string;
          downloadFailed: string;
          attachmentFailed: string;
          generic: string;
        };
        imageShortfall: string;
        voiceList: string;
        generationDefault: string;
        generationConflict: string;
        clearParameter: string;
        generationOn: string;
        generationOff: string;
        bindFix: string;
        bindPickerTitle: string;
        bindDragHint: string;
        bindSelf: string;
        bindTriggerTarget: string;
        bindEndSource: string;
        branchMatch: string;
        branchNoMatch: string;
        branchAll: string;
        branchAny: string;
        branchAnd: string;
        branchOr: string;
        branchPreview: string;
        branchAdd: string;
        branchRemove: string;
        branchLiteral: string;
        branchRef: string;
        branchString: string;
        branchNumber: string;
        branchBoolean: string;
        branchNull: string;
        branchGeneral: string;
        branchInvalid: string;
        branchRule: string;
        branchOperator: string;
        branchLeft: string;
        branchRight: string;
        branchOps: {
          eq: string;
          ne: string;
          empty: string;
          not_empty: string;
          gt: string;
          gte: string;
          lt: string;
          lte: string;
          contains: string;
          not_contains: string;
          starts_with: string;
          ends_with: string;
          is_true: string;
          is_false: string;
        };
        bindBranchAmbiguous: string;
        bindTargetUnsupported: string;
        bindingPathInvalid: string;
        bindingNodeMissing: string;
        sourceSkipped: string;
        bindingEdgeMissing: string;
        bindingFieldMissing: string;
        bindingEdgeRemoved: string;
        bindingTypeMismatch: string;
        runInput: string;
        pickSource: string;
        insertVariable: string;
        appendVariable: string;
        expandEdit: string;
        templateLength: string;
        templateRenderedLength: string;
        renderPreview: string;
        renderPreviewUnavailable: string;
        literalPlaceholder: string;
        pathGuidance: string;
        arrayItem: string;
        arrayIndex: string;
        sourceSearch: string;
        sourceEmpty: string;
        sourceNoMatch: string;
        edgeRemove: string;
      };
      system: {
        title: string;
        updateTitle: string;
        updateContent: string;
        updateConfirm: string;
        updateCancel: string;
      };
      common: {
        action: string;
        add: string;
        addSuccess: string;
        backToHome: string;
        back: string;
        batchDelete: string;
        cancel: string;
        close: string;
        check: string;
        selectAll: string;
        expandColumn: string;
        columnSetting: string;
        config: string;
        confirm: string;
        delete: string;
        deleteSuccess: string;
        confirmDelete: string;
        confirmDisable: string;
        detail: string;
        edit: string;
        export: string;
        backgroundExport: string;
        exportQueued: string;
        warning: string;
        error: string;
        index: string;
        keywordSearch: string;
        logout: string;
        logoutConfirm: string;
        lookForward: string;
        modify: string;
        modifySuccess: string;
        more: string;
        noData: string;
        next: string;
        operate: string;
        pleaseCheckValue: string;
        refresh: string;
        reset: string;
        search: string;
        switch: string;
        businessContext: string;
        shellExtensionUnavailable: string;
        tip: string;
        trigger: string;
        update: string;
        updateSuccess: string;
        userCenter: string;
        yesOrNo: {
          yes: string;
          no: string;
        };
      };
      request: {
        failed: string;
        logout: string;
        logoutMsg: string;
        logoutWithModal: string;
        logoutWithModalMsg: string;
        refreshToken: string;
        tokenExpired: string;
      };
      concurrency: {
        keyRequired: string;
        conflict: string;
        inProgress: string;
        revisionConflict: string;
        resourceLocked: string;
      };
      theme: {
        themeDrawerTitle: string;
        tabs: {
          appearance: string;
          layout: string;
          general: string;
          preset: string;
        };
        appearance: {
          themeSchema: { title: string } & Record<UnionKey.ThemeScheme, string>;
          grayscale: string;
          colourWeakness: string;
          themeColor: {
            title: string;
            followPrimary: string;
            semanticTitle: string;
            semanticLocked: string;
            semanticLockedDesc: string;
          } & Record<Theme.ThemeColorKey, string>;
          recommendColor: string;
          recommendColorDesc: string;
          themeRadius: {
            title: string;
            lockedDesc: string;
          };
          preset: {
            title: string;
            brandTitle: string;
            apply: string;
            applySuccess: string;
            applyFailed: string;
            [key: string]:
              | {
                  name: string;
                  desc: string;
                }
              | string;
          };
        };
        layout: {
          layoutMode: { title: string } & Record<UnionKey.ThemeLayoutMode, string> & {
              [K in `${UnionKey.ThemeLayoutMode}_detail`]: string;
            };
          submenu: {
            title: string;
            showIcons: string;
            showIconsTip: string;
            showGroupIcons: string;
            showGroupIconsTip: string;
            collapsibleGroups: string;
            collapsibleGroupsTip: string;
            twoColumn: string;
            twoColumnTip: string;
          };
          tab: {
            title: string;
            visible: string;
            cache: string;
            cacheTip: string;
            height: string;
            mode: { title: string } & Record<UnionKey.ThemeTabMode, string>;
            closeByMiddleClick: string;
            closeByMiddleClickTip: string;
          };
          header: {
            title: string;
            height: string;
            breadcrumb: {
              visible: string;
              showIcon: string;
            };
          };
          sider: {
            title: string;
            inverted: string;
            width: string;
            collapsedWidth: string;
            widthLockedDesc: string;
            autoSelectFirstMenu: string;
            autoSelectFirstMenuTip: string;
          };
          footer: {
            title: string;
            visible: string;
            fixed: string;
            height: string;
            right: string;
          };
          content: {
            title: string;
            scrollMode: { title: string; tip: string } & Record<UnionKey.ThemeScrollMode, string>;
            page: {
              animate: string;
              mode: { title: string } & Record<UnionKey.ThemePageAnimateMode, string>;
            };
            fixedHeaderAndTab: string;
          };
        };
        general: {
          title: string;
          watermark: {
            title: string;
            visible: string;
            text: string;
            enableUserName: string;
            enableTime: string;
            timeFormat: string;
          };
          multilingual: {
            title: string;
            visible: string;
          };
          globalSearch: {
            title: string;
            visible: string;
          };
        };
        configOperation: {
          copyConfig: string;
          copySuccessMsg: string;
          resetConfig: string;
          resetSuccessMsg: string;
        };
      };
      menu: {
        ai: {
          root: { title: string };
          providers: { title: string };
          models: { title: string };
          agents: { title: string };
          agent_slots: { title: string };
          knowledge: { title: string };
          workspace: { title: string };
          workflows: { title: string };
          workflow_editor: { title: string };
          agent_builder: { title: string };
        };
      };
      route: Record<I18nRouteKey, string>;
      page: {
        knowledge: {
          title: string;
          subtitle: string;
          createBase: string;
          editBase: string;
          search: string;
          allStatus: string;
          selectBase: string;
          name: string;
          code: string;
          status: string;
          updatedAt: string;
          description: string;
          visibility: string;
          private: string;
          tenant: string;
          embeddingAlias: string;
          embeddingAliasPlaceholder: string;
          embeddingAliasLoadFailed: string;
          currentAliasUnavailable: string;
          chunking: string;
          chunkSize: string;
          chunkOverlap: string;
          topK: string;
          minScore: string;
          enable: string;
          disable: string;
          documents: string;
          addDocument: string;
          documentName: string;
          contentType: string;
          preview: string;
          ingestionStatus: string;
          embeddingMissing: string;
          retry: string;
          reindex: string;
          retryRequested: string;
          retrievalTest: string;
          retrievalRequiresEnabled: string;
          retrievalIndexNotReady: string;
          queryPlaceholder: string;
          run: string;
          noResults: string;
          previewCitation: string;
          noHeading: string;
          citationAvailable: string;
          citationStale: string;
          noEmbedding: string;
          noEmbeddingHint: string;
          loadFailed: string;
          loadDocumentsFailed: string;
          permissionRevoked: string;
          saveFailed: string;
          statusFailed: string;
          deleteFailed: string;
          addDocumentFailed: string;
          retryFailed: string;
          retrievalFailed: string;
          citationFailed: string;
          confirmDeleteBase: string;
          confirmDeleteDocument: string;
          editDocument: string;
          editSave: string;
          editSaved: string;
          editLoadFailed: string;
          editSaveFailed: string;
          editUnsupported: string;
          editTooLarge: string;
          editDecodeFailed: string;
          editConflict: string;
          editDiscardConfirm: string;
          editReloadConfirm: string;
          editCopy: string;
          editCopied: string;
          editCopyFailed: string;
          editReload: string;
          editOpenPreview: string;
          validation: { name: string };
        };
        aiAgents: {
          title: string;
          create: string;
          openBuilder: string;
          duplicate: string;
          reconcile: string;
          keyword: string;
          managed: string;
          enable: string;
          disable: string;
          publishFirstVersion: string;
          resultCount: string;
          avatarLabel: string;
          openAgent: string;
          moreActions: string;
          noDescription: string;
          hasDraft: string;
          builtinManaged: string;
          unpublished: string;
          updatedAt: string;
          empty: string;
          emptyFiltered: string;
          clearFilters: string;
          loadFailed: string;
          loadFailedHint: string;
          statusConfirmTitle: string;
          statusConfirm: string;
          sourceAll: string;
          statusAll: string;
          colName: string;
          colCode: string;
          colSource: string;
          colVisibility: string;
          colStatus: string;
          colVersion: string;
          source: Record<'builtin' | 'tenant' | 'personal', string>;
          visibility: Record<'private' | 'tenant', string>;
          status: Record<'draft' | 'enabled' | 'disabled', string>;
        };
        memoryWorkbench: {
          exactTime: string;
          range: string;
          userStatement: string;
          inference: string;
          toolSource: string;
          knowledgeSource: string;
          webSource: string;
          conversation: string;
          learning: string;
          title: string;
          intro: string;
          auto: string;
          history: string;
          experience: string;
          noExperience: string;
          kindSuccess: string;
          kindFailure: string;
          experienceDetail: string;
          expDerived: string;
          expObserved: string;
          expConfirmed: string;
          corrected: string;
          forgotten: string;
          back: string;
          clear: string;
          profile: string;
          noProfile: string;
          timeline: string;
          type: string;
          preference: string;
          fact: string;
          context: string;
          event: string;
          filter: string;
          unknownDate: string;
          count: string;
          noDates: string;
          all: string;
          project: string;
          agent: string;
          before: string;
          searchHint: string;
          status: string;
          sensitivity: string;
          normal: string;
          sensitive: string;
          restricted: string;
          search: string;
          noMatches: string;
          detail: string;
          occurred: string;
          unknown: string;
          observed: string;
          recorded: string;
          precision: string;
          validity: string;
          openStart: string;
          openEnd: string;
          confidence: string;
          source: string;
          sourceRevoked: string;
          traceSource: string;
          edit: string;
          remove: string;
          confirmDelete: string;
          editTitle: string;
          editHint: string;
          summary: string;
          content: string;
          date: string;
          datePrecision: string;
          exactDay: string;
          approx: string;
          cancel: string;
          save: string;
          clearTitle: string;
          clearHint: string;
          confirmWord: string;
          confirmHint: string;
          confirmClear: string;
          active: string;
          superseded: string;
          revoked: string;
          deleted: string;
          observing: string;
          expired: string;
          temporary: string;
          temporaryHint: string;
          privacy: string;
          savePrivacy: string;
          profileAddress: string;
          currentName: string;
          manage: string;
        };
        aiWorkspace: {
          backgroundTask: string;
          viewTaskResult: string;
          taskStatus: Record<'queued' | 'running' | 'completed' | 'failed' | 'cancelled' | 'timed_out', string>;
          taskError: Record<
            | 'model_not_found'
            | 'model_unavailable'
            | 'provider_unavailable'
            | 'attachment_unavailable'
            | 'invalid_request'
            | 'capability_not_supported'
            | 'model_protocol_unsupported'
            | 'generation_failed'
            | 'fallback',
            string
          >;
          locateMessage: string;
          runOptions: string;
          modelChoice: string;
          toolPermissions: string;
          permissionMode: Record<Api.AI.ToolPermissionMode, string>;
          permissionHint: Record<Api.AI.ToolPermissionMode, string>;
          permissionSaveFailed: string;
          reasoningEffort: string;
          effortDefault: string;
          effortOff: string;
          effortLow: string;
          effortMedium: string;
          effortHigh: string;
          reasoningUnavailable: string;
          title: string;
          assistant: string;
          newConversation: string;
          searchConversations: string;
          recent: string;
          archived: string;
          emptyRecent: string;
          emptyArchived: string;
          groupToday: string;
          groupYesterday: string;
          groupEarlier: string;
          loadingMore: string;
          noMore: string;
          loadFailedRetry: string;
          restore: string;
          rename: string;
          archive: string;
          actions: string;
          openConversations: string;
          collapseConversations: string;
          runDetails: string;
          memory: string;
          newChat: string;
          greeting: string;
          ready: string;
          readyShort: string;
          expandWorkspace: string;
          unavailable: string;
          suggestionPriority: string;
          suggestionExceptions: string;
          suggestionFeature: string;
          suggestionNext: string;
          reconnecting: string;
          offline: string;
          disclaimer: string;
          noRun: string;
          status: string;
          steps: string;
          modelCalls: string;
          toolCalls: string;
          renameTitle: string;
          save: string;
          addImage: string;
          addAttachment: string;
          removeImage: string;
          removeAttachment: string;
          imageUploading: string;
          retryImageUpload: string;
          imageLimit: string;
          queuedMessages: string;
          queuedAttachment: string;
          editQueued: string;
          removeQueued: string;
          interjectQueued: string;
          interjectPending: string;
          queueAttachmentUnavailable: string;
          attachmentLimit: string;
          attachmentUnsupported: string;
          documentUnavailable: string;
          documentUnsupported: string;
          documentTooLarge: string;
          documentUnsafe: string;
          documentUnsafeDocx: string;
          documentUnsafeXlsx: string;
          documentCorrupt: string;
          documentEmpty: string;
          documentParseFailed: string;
          clipboardImageUnsupported: string;
          promptInput: string;
          placeholder: string;
          stop: string;
          send: string;
          slotUnavailable: string;
          slotResolveFailed: string;
          createFailed: string;
          sendFailed: string;
          runFailed: string;
          unavailableGeneric: string;
          reconnectFallback: string;
          diagnosticContextWindow: string;
          diagnosticContextBudgetInvalid: string;
          diagnosticPageCaptureVisionRequired: string;
          diagnosticToolSurfaceNotProjected: string;
          runFailure: string;
          runFailureSimple: string;
          runBudgetFailure: string;
          runTimeout: string;
          runCancelled: string;
          runProviderUnavailable: string;
          runStreamProtocolError: string;
          completedToolsPreserved: string;
          scrollToBottom: string;
          scrollToBottomStreaming: string;
          shortcutHint: string;
          audioUnavailable: string;
          videoUnavailable: string;
          imageUnavailable: string;
          previewAttachment: string;
        };
        agentBuilder: {
          back: string;
          createTitle: string;
          editTitle: string;
          dirty: string;
          clean: string;
          draftSavedHint: string;
          showLeft: string;
          hideLeft: string;
          showRight: string;
          hideRight: string;
          versions: string;
          versionLabel: string;
          noVersions: string;
          saveMeta: string;
          createPublish: string;
          publishVersion: string;
          panePrompt: string;
          paneConfig: string;
          panePreview: string;
          groupBasic: string;
          editAvatar: string;
          avatarUpdated: string;
          avatarImageOnly: string;
          avatarUpdateFailed: string;
          tenantPlaceholder: string;
          builtinBaseTitle: string;
          systemManaged: string;
          builtinBaseHint: string;
          supplementTitle: string;
          supplementHint: string;
          supplementPlaceholder: string;
          customInstructionsTitle: string;
          customInstructionsHint: string;
          restoreBuiltin: string;
          restoreBuiltinTitle: string;
          restoreBuiltinContent: string;
          restoreBuiltinConfirm: string;
          instructionTooLong: string;
          name: string;
          code: string;
          description: string;
          source: string;
          sourcePersonal: string;
          sourceTenant: string;
          visibility: string;
          visibilityPrivate: string;
          visibilityTenant: string;
          modelAlias: string;
          modelAliasPlaceholder: string;
          generationParams: string;
          temperature: string;
          topP: string;
          maxOutputTokens: string;
          memoryPolicy: string;
          memoryInherit: string;
          memoryInheritedHint: string;
          memoryEnabled: string;
          memoryDisabled: string;
          memoryModel: string;
          memoryConsolidationModel: string;
          memoryConsolidationFallback: string;
          memoryAgentScope: string;
          tools: string;
          openToolPicker: string;
          toolPickerTitle: string;
          toolPickerHint: string;
          toolSearchPlaceholder: string;
          boundTools: string;
          noBoundTools: string;
          noToolCandidates: string;
          requiredTool: string;
          requiredToolReadonly: string;
          conditionalLoading: string;
          toolDiscovery: string;
          bind: string;
          bound: string;
          unbind: string;
          toolsAfterCreate: string;
          knowledge: string;
          openKnowledgePicker: string;
          knowledgePickerTitle: string;
          knowledgePickerHint: string;
          knowledgeSearchPlaceholder: string;
          boundKnowledge: string;
          noBoundKnowledge: string;
          noKnowledgeCandidates: string;
          noKnowledgeDescription: string;
          indexReady: string;
          knowledgeAfterCreate: string;
          diagnostics: string;
          diagnosticsHealthy: string;
          diagnosticsUnhealthy: string;
          diagnosticsAfterCreate: string;
          previewLiveTag: string;
          previewIdleSummary: string;
          previewPlaceholder: string;
          runPreview: string;
          stopPreview: string;
          clearPreview: string;
          chooseImages: string;
          removeImage: string;
          previewImageLimits: string;
          previewVisionUnsupported: string;
          toolCall: string;
          unknownTool: string;
          toolCallId: string;
          toolRequest: string;
          noToolRequest: string;
          toolResponse: string;
          toolResponseReceived: string;
          waitingToolResponse: string;
          previewBlocked: string;
          previewNeedInput: string;
          previewNeedAgent: string;
          previewAgentDisabled: string;
          previewSubscribeFailed: string;
          previewConversationTitle: string;
          previewConversationFailed: string;
          previewMaterializeFailed: string;
          previewSendFailed: string;
          previewRunFailed: string;
          previewFailed: string;
          leaveTitle: string;
          leaveContent: string;
          leaveConfirm: string;
          loadFailed: string;
          metaSaved: string;
          metaAndPromptSaved: string;
          createSuccess: string;
          publishSuccess: string;
          publishFailed: string;
          revisionConflict: string;
        };
        aiRun: {
          progress: string;
          completionNotice: string;
          cancel: string;
          resume: string;
          retry: string;
          terminal: Record<
            | 'repetitiveToolCall'
            | 'providerUnavailable'
            | 'modelUnavailable'
            | 'modelProtocolUnsupported'
            | 'authorizationChanged'
            | 'safetyRefusal'
            | 'contextUnavailable'
            | 'persistenceUnavailable'
            | 'cancelled'
            | 'operationFailed'
            | 'unknown',
            string
          >;
          status: Record<Api.AI.AgentRunStatus, string>;
        };
        setting: {
          title: string;
          empty: string;
          required: string;
          reset: string;
          resetConfirm: string;
          resetSuccess: string;
          secretConfigured: string;
          secretNotConfigured: string;
          secretKeepHint: string;
          secretClear: string;
          secretClearConfirm: string;
          navigationIndex: {
            title: string;
            summary: string;
            rebuild: string;
            rebuildQueued: string;
            states: Record<Api.Setting.NavigationIndexState, string>;
          };
          toolIndex: {
            title: string;
            summary: string;
            rebuild: string;
            rebuildQueued: string;
            states: Record<Api.Setting.NavigationIndexState, string>;
          };
        };
        attachment: {
          demoTitle: string;
          demoHint: string;
          dropOrClick: string;
          selectFiles: string;
          uploadVideoHint: string;
          uploadHint: string;
          cancel: string;
          retry: string;
          empty: string;
          preview: string;
          previewFailed: string;
          previewUnavailable: string;
          previewUnsupported: string;
          previewNotReady: string;
          previewTooLarge: string;
          previewTruncated: string;
          previewDecodeFailed: string;
          previewRenderFailed: string;
          openInNewWindow: string;
          download: string;
          unbind: string;
          confirmUnbind: string;
          confirmDelete: string;
          uploadSuccess: string;
          loadFailed: string;
          bindFailed: string;
          unbindFailed: string;
          deleteFailed: string;
          downloadFailed: string;
          noUploadPermission: string;
          noBindPermission: string;
          openPicker: string;
          pickerTitle: string;
          pickerMine: string;
          pickerUpload: string;
          pickerConfirm: string;
          pickerAssociate: string;
          alreadyAssociated: string;
          searchName: string;
          maxCountReached: string;
          loadingMore: string;
          noMore: string;
          loadMoreCap: string;
          centerTitle: string;
          detailTitle: string;
          fileName: string;
          contentType: string;
          size: string;
          statusLabel: string;
          statusAll: string;
          uploader: string;
          createdAt: string;
          links: string;
          noLinks: string;
          status: {
            queued: string;
            preparing: string;
            uploading: string;
            completing: string;
            success: string;
            failed: string;
            cancelled: string;
          };
          precheck: {
            size: string;
            ext: string;
            mime: string;
            empty: string;
          };
        };
        account: {
          title: string;
          createTitle: string;
          editTitle: string;
          rolesTitle: string;
          passwordTitle: string;
          username: string;
          usernameInvalid: string;
          displayName: string;
          status: string;
          roles: string;
          updatedAt: string;
          password: string;
          confirmPassword: string;
          passwordHint: string;
          passwordMismatch: string;
          assignRoles: string;
          resetPassword: string;
          externalIdentities: string;
          identitiesTitle: string;
          identityProvider: string;
          identityProviderPlaceholder: string;
          identityProviderInvalid: string;
          identitySubject: string;
          normalizedIdentifier: string;
          maskedIdentifier: string;
          verifiedAt: string;
          bindIdentity: string;
          unbindIdentity: string;
          confirmUnbindIdentity: string;
          noIdentities: string;
          identityBindSuccess: string;
          identityUnbindSuccess: string;
          enable: string;
          disable: string;
          confirmEnable: string;
          confirmDisable: string;
          enabled: string;
          disabled: string;
          builtin: string;
        };
        role: {
          title: string;
          createTitle: string;
          editTitle: string;
          permissionTitle: string;
          permissionSearch: string;
          selectedCount: string;
          superAdmin: string;
          superAdminDescription: string;
          allPermissions: string;
          code: string;
          name: string;
          description: string;
          status: string;
          type: string;
          builtin: string;
          custom: string;
          enabled: string;
          disabled: string;
          userCount: string;
          permissions: string;
          updatedAt: string;
          reloginRequired: string;
          reloginNow: string;
        };
        login: {
          visual: {
            tagline: string;
            intelligentCollaboration: string;
            trustedExecution: string;
            flexibleExtension: string;
          };
          common: {
            loginOrRegister: string;
            subtitle: string;
            userNamePlaceholder: string;
            phonePlaceholder: string;
            codePlaceholder: string;
            passwordPlaceholder: string;
            confirmPasswordPlaceholder: string;
            codeLogin: string;
            confirm: string;
            back: string;
            validateSuccess: string;
            loginSuccess: string;
            welcomeBack: string;
          };
          pwdLogin: {
            title: string;
            rememberMe: string;
            forgetPassword: string;
            register: string;
            otherAccountLogin: string;
            otherLoginMode: string;
            superAdmin: string;
            admin: string;
            user: string;
          };
          codeLogin: {
            title: string;
            getCode: string;
            reGetCode: string;
            sendCodeSuccess: string;
            imageCodePlaceholder: string;
          };
          register: {
            title: string;
            agreement: string;
            protocol: string;
            policy: string;
          };
          resetPwd: {
            title: string;
          };
          bindWeChat: {
            title: string;
          };
          redirect: {
            divider: string;
            invalidAuthorizeUrl: string;
            processing: string;
            failed: string;
            providerRejected: string;
            invalidCallback: string;
            backToLogin: string;
          };
        };
        home: {
          greeting: string;
          periodLateNight: string;
          periodMorning: string;
          periodAfternoon: string;
          periodEvening: string;
          defaultUser: string;
          workspaceLabel: string;
          welcomeSubtitle: string;
          startWork: string;
          continueTitle: string;
          continueSubtitle: string;
          confirmationTitle: string;
          openPage: string;
          opened: string;
          riskHigh: string;
          riskMedium: string;
          riskLow: string;
          modulesTitle: string;
          modulesSubtitle: string;
          noModules: string;
        };
        setup: {
          title: string;
          stepEnv: string;
          stepDatabase: string;
          stepRedisJobs: string;
          stepAdmin: string;
          stepComplete: string;
          goVersion: string;
          os: string;
          dsnSource: string;
          i18nLangs: string;
          i18nKeys: string;
          dsnFromEnv: string;
          dbHost: string;
          dbHostPlaceholder: string;
          dbPort: string;
          dbPortPlaceholder: string;
          dbName: string;
          dbNamePlaceholder: string;
          dbUser: string;
          dbUserPlaceholder: string;
          dbPassword: string;
          dbPasswordPlaceholder: string;
          dbConnectFail: string;
          dbConnectOk: string;
          testConnection: string;
          enableJobs: string;
          redisAddr: string;
          redisDb: string;
          embeddedWorker: string;
          redisPasswordEnv: string;
          testRedis: string;
          redisConnectOk: string;
          redisConnectFail: string;
          redisQueueCompatible: string;
          redisReachableQueueIncompatible: string;
          redisConnectionFailed: string;
          redisAuthenticationFailed: string;
          redisLuaUnavailable: string;
          redisQueueIncompatible: string;
          redisStatus: string;
          redisReachable: string;
          redisUnavailable: string;
          tenantName: string;
          tenantNamePlaceholder: string;
          adminUsername: string;
          adminUsernamePlaceholder: string;
          adminPassword: string;
          adminPasswordPlaceholder: string;
          confirmPassword: string;
          confirmPasswordPlaceholder: string;
          passwordMismatch: string;
          passwordTooShort: string;
          initialize: string;
          completeTitle: string;
          completeDesc: string;
          restartRequired: string;
          jobsWorkerHint: string;
          jobsEmbeddedHint: string;
          jobsDisabledHint: string;
          goLogin: string;
        };
      };
      form: {
        required: string;
        userName: FormMsg;
        phone: FormMsg;
        pwd: FormMsg;
        confirmPwd: FormMsg;
        code: FormMsg;
        email: FormMsg;
      };
      dropdown: Record<Global.DropdownKey, string>;
      icon: {
        themeConfig: string;
        themeSchema: string;
        lang: string;
        fullscreen: string;
        fullscreenExit: string;
        reload: string;
        collapse: string;
        expand: string;
        pin: string;
        unpin: string;
      };
      notification: {
        title: string;
        pageTitle: string;
        markRead: string;
        markAllRead: string;
        markAllReadSuccess: string;
        viewAll: string;
        empty: string;
        archive: string;
        archiveSuccess: string;
        unarchive: string;
        unarchiveSuccess: string;
        archived: string;
        unreadBadge: string;
        filterAll: string;
        filterUnread: string;
        filterArchived: string;
        filterPlaceholder: string;
      };
      codeViewer: {
        wordWrap: string;
        copy: string;
        copied: string;
        copyFailed: string;
      };
      runners: {
        details: string;
        overview: string;
        config: string;
        runtime: string;
        recent: string;
        total: string;
        successRate: string;
        successHint: string;
        failures: string;
        activeJobs: string;
        averageDuration: string;
        lastExecution: string;
        language: string;
        summary: string;
        credential: string;
        isRevoked: string;
        back: string;
        unavailable: string;
        jobsUnavailable: string;
        jobRecords: string;
        noJobs: string;
        viewRun: string;
        agentCommand: string;
        concurrency: string;
        yes: string;
        no: string;
        triggerSource: string;
        startedAt: string;
        finishedAt: string;
        executionScript: string;
        cleanSource: string;
        rawCommand: string;
        sourceUnavailable: string;
        commandUnavailable: string;
        legacyOutput: string;

        duration: string;
        durationSeconds: string;
        exitCode: string;

        refresh: string;
        credentials: string;
        generate: string;
        newHint: string;
        offlineHint: string;
        copyScript: string;
        name: string;
        status: string;
        heartbeat: string;
        protocol: string;
        capacity: string;
        labels: string;
        registered: string;
        online: string;
        offline: string;
        disconnect: string;
        disconnectConfirm: string;
        deleteOnlineHint: string;
        deleteConfirm: string;
        noTokens: string;
        revoked: string;
        active: string;
        pending: string;
        collect: string;
        created: string;
        lastUsed: string;
        revoke: string;
        revokeConfirm: string;
        runOnNode: string;
        oneTime: string;
        copySecret: string;
        labelsHint: string;
        runHint: string;
        done: string;
        copied: string;
        copyFailed: string;
      };
      operations: {
        jobsTitle: string;
        outboxTitle: string;
        jobDetail: string;
        outboxDetail: string;
        jobType: string;
        eventType: string;
        aggregate: string;
        statusLabel: string;
        progress: string;
        attempts: string;
        createdAt: string;
        updatedAt: string;
        occurredAt: string;
        cancelJob: string;
        retry: string;
        confirmAction: string;
        success: string;
        error: string;
        payload: string;
        handler: string;
        status: {
          pending_enqueue: string;
          queued: string;
          running: string;
          retrying: string;
          succeeded: string;
          failed: string;
          dead: string;
          cancelled: string;
          pending: string;
          processing: string;
          published: string;
        };
      };
      auditLog: {
        title: string;
        detail: string;
        occurredAt: string;
        actor: string;
        userId: string;
        userKeyword: string;
        actorType: string;
        result: string;
        success: string;
        failure: string;
        resource: string;
        resourceType: string;
        resourceId: string;
        client: string;
        summary: string;
        requestId: string;
        permission: string;
        actions: { system_audit_log_list: string; system_audit_log_get: string };
      };
      logCenter: {
        title: string;
        detail: string;
        noProvider: string;
        timestamp: string;
        level: string;
        source: string;
        service: string;
        component: string;
        keyword: string;
        message: string;
        correlation: string;
        attributes: string;
      };
      aiModel: {
        protocol: string;
        protocols: string;
        selectProtocols: string;
        chooseProtocol: string;
        noProtocol: string;
        deleteProviderConfirm: string;
        discoveryProtocol: string;
        discoveryUnsupported: string;
        deploymentProtocol: string;
        selectDeploymentProtocol: string;
        sharedEndpoint: string;
        alias: string;
        bindAlias: string;
        enabled: string;
        disabled: string;
        editTitle: string;
        createTitle: string;
        codeInvalid: string;
        codePlaceholder: string;
        aliasCodeInvalid: string;
        aliasCodePlaceholder: string;
        deleteConfirm: string;
        aliasReferenced: string;
        inputModalities: string;
        outputModalities: string;
        capabilities: string;
        visionNeedsImage: string;
        contextWindow: string;
        maxOutputTokens: string;
        availableInputTokens: string;
        tokenBudgetHelp: string;
        discoveryLimitsRequired: string;
        contextBudgetInvalid: string;
        contextBudgetErrors: Record<'positiveInteger' | 'outputWithinWindow' | 'inputCapacity', string>;
        modalities: Record<(typeof import('@/constants/ai').MODEL_MODALITIES)[number], string>;
        features: Record<(typeof import('@/constants/ai').MODEL_FEATURES)[number], string>;
        structuredOutputStrategies: Record<
          (typeof import('@/constants/ai').STRUCTURED_OUTPUT_STRATEGIES)[number],
          string
        >;
      };
      chat: {
        thinking: string;
        thinkingThinking: string;
        thinkingCompaction: string;
        contextUsage: string;
        contextUsed: string;
        contextThreshold: string;
        reasoningComplete: string;
        processNarration: string;
        thinkingContext: string;
        thinkingToolSearch: string;
        thinkingToolLoad: string;
        thinkingToolExecute: string;
        thinkingPageCapture: string;
        thinkingFinalize: string;
        thinkingSlow: string;
        playAudio: string;
        videoAttachment: string;
        imageAttachment: string;
        documentAttachment: string;
        toolProcessed: string;
        toolCall: string;
        toolRunning: string;
        toolSuccess: string;
        toolSuccessAfterDeferral: string;
        toolFailed: string;
        toolRejected: string;
        toolRehydrated: string;
        toolDeferred: string;
        toolWaiting: string;
        toolArguments: string;
        toolResult: string;
        toolTechnicalDetails: string;
        toolIdentifier: string;
        toolCallIdentifier: string;
        navigationSearching: string;
        navigationProcessed: string;
        navigationEmpty: string;
        navigationOpen: string;
        navigationUnavailable: string;
        navigationSearchError: string;
        navigationOffline: string;
        navigationDegraded: string;
        pageCapturing: string;
        copy: string;
        copied: string;
        copyMessage: string;
        copyResponse: string;
        copyCode: string;
        codeLanguage: string;
        viewRunDetails: string;
        retryRun: string;
        streamingLive: string;
        today: string;
        yesterday: string;
        stepModel: string;
        stepToolSearch: string;
        stepToolLoad: string;
        stepToolExecute: string;
        stepContextAssemble: string;
        stepFinalize: string;
      };
      toolConfirmation: {
        title: string;
        securityGate: string;
        singleUseNotice: string;
        sensitiveField: string;
        tool: string;
        arguments: string;
        callId: string;
        technicalDetails: string;
        fallbackSummary: string;
        reject: string;
        approveOnce: string;
        risk: Record<'low' | 'medium' | 'high' | 'critical', string>;
        sideEffect: Record<'none' | 'read' | 'write' | 'external' | 'paid' | 'destructive', string>;
      };
      notificationAdmin: {
        templateTitle: string;
        deliveryTitle: string;
        filterStatus: string;
        filterChannel: string;
        tabAll: string;
        editTemplate: string;
        preview: string;
        previewTitle: string;
        render: string;
        renderResult: string;
        invalidJson: string;
        resetConfirm: string;
        retry: string;
        retryConfirm: string;
        retrySuccess: string;
        noOverride: string;
        overrideOn: string;
        overrideOff: string;
        colDefinition: string;
        colPriority: string;
        colChannel: string;
        colLocale: string;
        colDefaultSubject: string;
        colOverride: string;
        colOverrideUpdated: string;
        colId: string;
        colRecipient: string;
        colStatus: string;
        colAttempts: string;
        colLastError: string;
        colFailedAt: string;
        colCreatedAt: string;
        formDefinitionKey: string;
        formSubject: string;
        formBody: string;
        formEnabled: string;
        formVariables: string;
        formSource: string;
        formTitle: string;
        formSummary: string;
        priorityLow: string;
        priorityNormal: string;
        priorityHigh: string;
        priorityCritical: string;
        channelInApp: string;
        channelEmail: string;
        channelSms: string;
        channelWebhook: string;
        channelIm: string;
        statusPending: string;
        statusQueued: string;
        statusSent: string;
        statusDelivered: string;
        statusFailed: string;
        statusDead: string;
        categoryUser: string;
        categorySecurity: string;
        categorySystem: string;
        detailTitle: string;
        detailInfo: string;
        detailContent: string;
        detailError: string;
        detailDefinitionKey: string;
        detailLocale: string;
        detailProvider: string;
        detailExternalId: string;
        detailSentAt: string;
        detailDeliveredAt: string;
        detailScheduledAt: string;
        noContent: string;
      };
      datatable: {
        itemCount: string;
        fixed: {
          left: string;
          right: string;
          unFixed: string;
        };
      };
    };

    type GetI18nKey<T extends Record<string, unknown>, K extends keyof T = keyof T> = K extends string
      ? T[K] extends Record<string, unknown>
        ? `${K}.${GetI18nKey<T[K]>}`
        : K
      : never;

    type I18nKey = GetI18nKey<Schema>;

    type TranslateOptions<Locales extends string> = import('vue-i18n').TranslateOptions<Locales>;

    interface $T {
      (key: I18nKey): string;
      (key: I18nKey, plural: number, options?: TranslateOptions<LangType>): string;
      (key: I18nKey, defaultMsg: string, options?: TranslateOptions<I18nKey>): string;
      (key: I18nKey, list: unknown[], options?: TranslateOptions<I18nKey>): string;
      (key: I18nKey, list: unknown[], plural: number): string;
      (key: I18nKey, list: unknown[], defaultMsg: string): string;
      (key: I18nKey, named: Record<string, unknown>, options?: TranslateOptions<LangType>): string;
      (key: I18nKey, named: Record<string, unknown>, plural: number): string;
      (key: I18nKey, named: Record<string, unknown>, defaultMsg: string): string;
    }
  }

  /** Service namespace */
  namespace Service {
    /** Other baseURL key */
    type OtherBaseURLKey = 'demo';

    interface ServiceConfigItem {
      /** The backend service base url */
      baseURL: string;
      /** The proxy pattern of the backend service base url */
      proxyPattern: string;
    }

    interface OtherServiceConfigItem extends ServiceConfigItem {
      key: OtherBaseURLKey;
    }

    /** The backend service config */
    interface ServiceConfig extends ServiceConfigItem {
      /** Other backend service config */
      other: OtherServiceConfigItem[];
    }

    interface SimpleServiceConfig extends Pick<ServiceConfigItem, 'baseURL'> {
      other: Record<OtherBaseURLKey, string>;
    }

    /** The backend service response data */
    type Response<T = unknown> = {
      /** The backend service response code */
      code: string;
      /** The backend service response message */
      msg: string;
      /** The backend service response data */
      data: T;
    };

    /** The demo backend service response data */
    type DemoResponse<T = unknown> = {
      /** The backend service response code */
      status: string;
      /** The backend service response message */
      message: string;
      /** The backend service response data */
      result: T;
    };
  }
}
